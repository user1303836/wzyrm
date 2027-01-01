<script lang="ts">
  import { useMessageEdits } from '../lib/messageEdits.svelte';
  import { copyFeedback } from '../lib/copyFeedback';
  import { articleSource, copyableText } from '../lib/article';
  import { autofocus, focusPanel, gridNeighbor, overlayDrag } from '../lib/focus';
  import { fitViewport } from '../lib/mobile';
  import { dismissLayer } from '../lib/layerStack';
  import { onMount, tick, untrack } from 'svelte';
  import type { Attachment, Channel, GridDensity, ImageSignature, Item, SavedViewState, StatusResponse, Tag } from '../lib/types';
  import { unchangedForm } from '../lib/nameForm';
  import { listColumnSortLabel, pinnedViewState, pinViewDefaults, workspaceState, type PinSortChoice, type QuickFindState, type WorkspaceState } from '../lib/navHistory';
  import {
    clearRecentSearches, formatUsage, recallItems, recentSearches, rememberOpened, rememberSearch, selectedResult, withoutChannelScope,
    type FindSelection, type RecallHit as Hit
  } from '../lib/exploreMemory';
  import { resolveDateFilterParams } from '../lib/dateFilter';
  import { channelIndex } from '../lib/channels';
  import { matchedAttachments, taggedItem } from '../lib/tags';
  import { fetchChannelItems, fetchGlobalItems, fetchItem, searchPage, searchSimilar, sendToClipboard } from '../lib/api';
  import { copyAttachments, copyResultToast, copyTextWithFallback, revealAttachment } from '../lib/assetActions';
  import { detectDefaultDevice, formatBytes, formatRelativeDate, formatTimeExact } from '../lib/format';
  import { isCompositionKey, altArrowStep, isEditing, isMacPlatform } from '../lib/hotkeys';
  import { firstRun, firstRunKey } from '../lib/firstRun';
  import { clipboardSearch, hasNestedQuickFindPanel, highlightTitleParts, itemTitle, matchedLink, matchingAttachments, matchParts, queryOwnsKey, quickFindJump, quickFindPageSize, quickFindResults, resolveQuickFindEvidence, resultSwatches, searchTerms, splitByDevice, usageHistory, type QuickFindTarget } from '../lib/quickFind';
  import { loadUsage, recordUsage, syncUsage, usageChanged } from '../lib/usage';
  import { capitalize, editSearch, normalizePageUrl, orientations, panelFor, parseSearchFilters, toggleFilter, typeLabels, updateSearchText, type FilterPanel } from '../lib/searchFilters';
  import ChannelSymbol from './ChannelSymbol.svelte';
  import { isStagedImage } from '../lib/stagedFiles';
  import SearchFilterMenu from './SearchFilterMenu.svelte';
  import {
    beginNativePointerDrag, fileManagerRevealLabel, isTauri, onFileDragStarted, openExternalUrl,
    openFloatWindow, prewarmDragAttachments, saveAttachmentToDownloads, setBrowserAttachmentDragData, shouldIgnoreFileDrop
  } from '../lib/native';
  import { addedMessage, itemDragFiles, shelfEntry, type ShelfStore, type ShelfTarget } from '../lib/shelf';
  import { savedRegionFile } from '../lib/pieces';
  import ShareDialog from './ShareDialog.svelte';
  import AroundTimeDrawer from './AroundTimeDrawer.svelte';
  import TakePanel from './TakePanel.svelte';
  import AssetPreview from './AssetPreview.svelte';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import Icon, { type IconName } from './Icon.svelte';
  import { shouldShowTakeColdStartRow } from '../lib/take';
  import {
    closeTakeSession,
    hasActiveTakeWork,
    isTakeSessionOpen,
    markQuickFindMounted,
    openTakeSession,
    resetTakeSessionOnLibrarySwitch,
    scheduleQuickFindUnmount,
    subscribeTakeSession
  } from '../lib/takeSession';

  let {
    floating = false, scopeChannelSlug = null, initialQuery = '', initialState, initialImage = null, workspace, channels, tags = [], recentItems = [],
    recentRevision = 0, deviceName = detectDefaultDevice(), libraryId, shelf, status, onClose, onSelectChannel, onSelectItem, onPinView
  }: {
    floating?: boolean;
    scopeChannelSlug?: string | null;
    initialQuery?: string;
    initialState?: QuickFindState;
    initialImage?: Attachment | null;
    workspace?: WorkspaceState & { query: string; title: string };
    channels: Channel[];
    tags?: Tag[];
    recentItems?: Item[];
    recentRevision?: number;
    deviceName?: string;
    libraryId: string | null;
    shelf: ShelfStore;
    status?: StatusResponse | null;
    onClose: () => void;
    onSelectChannel: (slug: string) => void | Promise<void>;
    onSelectItem: (item: Item, request: AbortController, target?: QuickFindTarget) => void | Promise<void>;
    onPinView?: (name: string, query: string, state: SavedViewState) => Promise<string>;
  } = $props();

  type Action = { label: string; icon: IconName; shortcut?: string; run: (event?: MouseEvent) => void | Promise<void> };
  type ResultGroup = { label: string; strip: boolean; hits: Hit[]; start: number };

  const native = isTauri();
  const mod = isMacPlatform ? '⌘' : 'Ctrl+';
  let remote = $state.raw<Item[] | null>(null);
  const types = ['image', 'audio', 'video', 'link', 'file'] as const;
  const attributes = ['When', 'Where', 'Device', 'Color', 'Format'] as const;
  let query = $state(untrack(() => initialQuery && initialState?.highlightedId == null && !/\s$/.test(initialQuery) ? initialQuery + ' ' : initialQuery));
  let literal = $state(untrack(() => initialState?.literal ?? false));
  let visual = $state.raw<{ name: string; source: string | File | ImageSignature } | null>(
    untrack(() => initialState?.visual ? { ...initialState.visual }
      : initialImage ? { name: initialImage.filename, source: initialImage.id } : null)
  );
  let dropActive = $state(false);
  let picker: HTMLInputElement;
  let panel = $state<{ title: FilterPanel; left: number; top: number; edit: number } | null>(null);
  const parsed = $derived(parseSearchFilters(query, undefined, literal));
  const chips = $derived(parsed.filters);
  const pageIndex = $derived(chips.findIndex(chip => chip.kind === 'url'));
  const usageSearch = $derived(chips.some(chip => chip.kind === 'used' || chip.kind === 'action'));
  let scopeCleared = $state(false);
  const scope = $derived(scopeCleared || chips.some(c => c.kind === 'in') ? null : scopeChannelSlug);
  const scopeId = $derived(scope && (channels.find((c) => c.slug === scope)?.id ?? scope));
  const currentChannels = $derived(channelIndex(channels));
  let previousChannels = untrack(() => channels);
  let recents = $state.raw<Item[] | null>(null);
  let recall = $state.raw<{ used: Hit[]; opened: Hit[] }>({ used: [], opened: [] });
  let searches = $state.raw<string[]>([]);
  let memoryRevision = $state(0);
  let results = $state.raw<Item[]>([]);
  let total = $state<number>();
  let hasMore = $state(false);
  let loadingMore = $state(false);
  let moreError = $state(false);
  let wanted = untrack(() => Math.max(initialState?.resultCount ?? 0, quickFindPageSize));
  let loadMore: () => void = () => {};
  let retrySearch: () => void = () => {};
  let loading = $state(false);
  let indexing = $state(false);
  let recentError = $state(false);
  let searchError = $state('');
  let grid = $state(untrack(() => initialState?.grid ?? false));
  let dialogHeight = $state(0);
  const compact = $derived(dialogHeight > 0 && dialogHeight < 480);
  const short = $derived(compact && dialogHeight < 280);
  let showFilterBar = $state<boolean>();
  const filters = $derived(showFilterBar ?? !compact);
  let pinning = $state(false);
  let pinName = $state('');
  let pinMode = $state<WorkspaceState['viewMode']>('stream');
  let pinSort = $state<PinSortChoice>('newest');
  let pinDensity = $state<GridDensity>('standard');
  let includeFilters = $state(false);
  let menu = $state(false);
  let sharing = $state.raw<ShelfTarget[] | null>(null);
  let aroundAnchor = $state.raw<Item | null>(null);
  let takeOpen = $state(untrack(() => !floating && isTakeSessionOpen(libraryId)));
  let takeBusy = $state(untrack(() => !floating && hasActiveTakeWork(libraryId)));
  let prevTakeLibraryId = untrack(() => libraryId);
  let takeSaved = $state.raw<{
    query: string;
    literal: boolean;
    scopeCleared: boolean;
    selected: FindSelection | null;
    scrollTop: number;
  } | null>(null);
  let actionIndex = $state(0);
  let busy = $state(false);
  let notice = $state('');
  let selected = $state.raw<FindSelection | null>(
    untrack(() => initialState?.highlightedId ? { id: initialState.highlightedId, attachmentId: initialState.attachmentId } : null)
  );
  let overrides = $state<Record<string, string>>({});
  let overlay: HTMLDivElement;
  let dialog: HTMLDivElement;
  let input: HTMLInputElement;
  let list: HTMLDivElement;
  let resultBounds = $state<DOMRectReadOnly>();
  let furthest = $state(0);

  function scrollResults() {
    if (!grid) furthest = Math.max(furthest, list.scrollTop);
  }

  let noticeTimer: ReturnType<typeof setTimeout> | undefined;
  let disposed = false;
  let dragging = false;
  let reuseHint = $state(false);
  let firstSearch = true;
  let immediate = false;
  const pendingJump = quickFindJump();
  let takeJumpController: AbortController | null = null;
  let held = $state.raw<{ channels: Channel[]; groups: ResultGroup[] }>();
  let pointer: { x: number; y: number } | undefined;

  const term = $derived(parsed.query);
  // Recent rows are 51px with padding. Match text alone is 75px.
  const detailedRows = $derived(Math.ceil((furthest + (resultBounds?.height ?? 600)) / (term ? 75 : 51)) + 3);
  const searching = $derived(Boolean(term || visual));
  const unscoped = $derived(withoutChannelScope(term));
  const search = $derived(scope && searching && unscoped === null ? `in:#${scope} ${term}`.trim() : term);
  const rememberedQuery = $derived(
    visual ? '' : scope && query.trim() && !chips.some((chip) => chip.kind === 'in') ? `in:#${scope} ${query.trim()}` : query.trim()
  );
  const pinQuery = $derived(visual ? '' : search || workspace?.query || '');
  const pinColumnSort = $derived(
    !search && pinMode === 'list' && workspace?.viewMode === 'list' && workspace.filesSort.column !== 'Saved'
      ? listColumnSortLabel(workspace.filesSort) : null
  );
  $effect(() => {
    if (pinSort === 'column' && !pinColumnSort) {
      pinSort = search ? 'relevance' : workspace?.sort ?? 'newest';
    }
  });
  const workspaceFilters = $derived([
    workspace && workspace.typeFilter !== 'all' ? workspace.typeFilter : '',
    resolveDateFilterParams(workspace?.dateFilter ?? null)?.label,
    pinMode === 'list' && workspace?.library?.filename,
    pinMode === 'list' && workspace?.library?.extension != null &&
      (workspace.library.extension ? '.' + workspace.library.extension : 'No extension')
  ].filter(Boolean).join(' · '));
  const devices = $derived.by(() => {
    const names = ['phone', deviceName, ...(recents ?? recentItems).map(it => it.source_device || '')];
    const unique = new Map<string, string>();
    for (const name of names) {
      const key = name.trim().toLowerCase();
      if (key && !unique.has(key)) unique.set(key, name.trim());
    }
    return [...unique.values()];
  });
  const imageFilters = $derived(Boolean(visual || chips.some(c =>
    (c.kind === 'type' && c.value === 'image') || ['color', 'orient', 'is'].includes(c.kind)
  )));
  const highlightTerms = $derived(searchTerms(term).filter((word) => word.length >= 2));

  $effect(() => {
    const changes = channelIndex(channels, previousChannels);
    previousChannels = channels;
    if (changes.renamed.size) query = changes.query(untrack(() => query));
  });

  $effect(() => {
    void scopeId;
    void libraryId;
    takeJumpController?.abort();
    takeJumpController = null;
    recents = remote = null;
    recall = { used: [], opened: [] };
  });

  $effect(() => {
    if (floating) return;
    const lib = libraryId;
    if (lib !== prevTakeLibraryId) {
      const oldLib = prevTakeLibraryId;
      prevTakeLibraryId = lib;
      takeJumpController?.abort();
      takeJumpController = null;
      resetTakeSessionOnLibrarySwitch(oldLib);
      takeOpen = isTakeSessionOpen(lib);
      takeBusy = hasActiveTakeWork(lib);
    }
    takeBusy = hasActiveTakeWork(lib);
    return subscribeTakeSession(lib, (session) => {
      const activeWork =
        session.activePublish !== null ||
        session.activeBrowserPrepare !== null ||
        session.phase === 'publishing' ||
        session.browserDispatchActive;
      takeBusy = activeWork;
      if (session.open || activeWork) {
        takeOpen = true;
      }
    });
  });

  $effect(() => {
    const slug = scopeId;
    void libraryId;
    void recentRevision;
    const controller = new AbortController();
    const signal = controller.signal;
    recentError = false;
    const request = slug ? fetchChannelItems(slug, { limit: quickFindPageSize, signal })
      : fetchGlobalItems('everything', undefined, quickFindPageSize, { signal });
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
    if (searching) return;
    void memoryRevision;
    const library = libraryId;
    const channel = scope;
    searches = recentSearches(library, channel);
    const controller = new AbortController();
    const { signal } = controller;
    const cached = [...recentItems, ...(recents ?? [])];
    void loadUsage(library, channel ? 'in:#' + channel : '', cached, signal, true).then(async used => {
      if (signal.aborted) return;
      const legacy = !used.length && usageHistory(library).some(entry => !entry.lastUsed);
      const history = await recallItems(library, cached, (id) => fetchItem(id, signal), legacy ? undefined : used);
      if (!signal.aborted) recall = history;
    }).catch(() => { if (!signal.aborted) recall = { used: [], opened: [] }; });
    return () => controller.abort();
  });

  $effect.pre(() => {
    void search;
    void visual;
    void libraryId;
    loading = searching;
    held = undefined;
    pendingJump.cancel();
    results = [];
    total = undefined;
    hasMore = loadingMore = moreError = false;
    if (!firstSearch) {
      selected = null;
      wanted = quickFindPageSize;
    }
    firstSearch = false;
    overrides = {};
    menu = false;
    furthest = 0;
    if (list) list.scrollTop = 0;
  });

  $effect(() => {
    const q = search;
    void recentRevision;
    const seed = visual;
    const usage = usageSearch && !seed;
    const library = libraryId;
    if (usage) void memoryRevision;
    searchError = '';
    loadingMore = moreError = false;
    loading = Boolean(q || seed);
    indexing = false;
    const initialDelay = immediate ? 0 : 90;
    immediate = false;
    if (seed) pinning = false;
    if (!q && !seed) return;
    const controller = new AbortController();
    const { signal } = controller;
    let delay = 400;
    let running = false;
    async function refresh(append = false) {
      if (running || signal.aborted) return;
      running = true;
      if (append) {
        loadingMore = true;
        moreError = false;
      }
      try {
        if (usage) {
          const items = await loadUsage(library, q, [...recentItems, ...(recents ?? [])], signal);
          if (!signal.aborted) {
            results = items;
            total = items.length;
          }
          return;
        }
        const count = append ? results.length + quickFindPageSize : wanted;
        const page = await quickFindResults(async (offset, limit) => {
          const response = seed ? await searchSimilar(seed.source, q, signal, offset, limit)
            : await searchPage(q, limit, signal, undefined, offset);
          if (!signal.aborted && seed && response.signature) seed.source = response.signature;
          return response;
        }, signal, count, append ? results : [], append ? total : undefined);
        if (signal.aborted) return;
        wanted = count;
        results = page.results;
        total = page.total;
        hasMore = page.more;
        indexing = page.indexing;
        if (indexing) {
          timer = setTimeout(refresh, delay);
          delay = Math.min(4000, delay * 2);
        }
      } catch (error) {
        if (!signal.aborted) {
          if (append) {
            moreError = true;
            return;
          }
          if (usage) results = [];
          indexing = false;
          searchError = seed && error instanceof Error ? error.message : 'Couldn’t reach the hub. Showing available items.';
        }
      } finally {
        running = false;
        if (!signal.aborted) {
          loading = loadingMore = false;
          if ((!indexing || results.length) && pendingJump.take()) {
            void perform(() => jump(active, currentChannel));
          }
        }
      }
    }
    let timer = setTimeout(refresh, initialDelay);
    retrySearch = () => {
      if (running || signal.aborted || !searchError) return;
      clearTimeout(timer);
      held = undefined;
      pendingJump.cancel();
      searchError = '';
      loading = true;
      input.focus({ preventScroll: true });
      void refresh();
    };
    loadMore = () => {
      if (running || loading || !hasMore || signal.aborted) return;
      clearTimeout(timer);
      held = undefined;
      input.focus({ preventScroll: true });
      void refresh(true);
    };
    return () => { clearTimeout(timer); controller.abort(); };
  });

  const liveChannels = $derived.by(() => {
    if (!term || visual || scope) return [];
    if (query.trim() === '#_') return channels.filter(c => c.slug === '_');
    if (chips.length || term.includes(':')) return [];
    const value = term.normalize('NFC').toLowerCase().replace(/^#/, '');
    return channels.filter((c) => c.slug.normalize('NFC').includes(value) || c.name.normalize('NFC').toLowerCase().includes(value)).slice(0, 4);
  });

  const channelHits = $derived(held
    ? held.channels.flatMap(channel => liveChannels.find(current => current.id === channel.id) ?? [])
    : liveChannels);
  const cached = $derived(recentItems.filter((item) => !item._queued && (!scope || item.channel_slug === scope)));
  const liveGroups = $derived.by(() => {
    const groups: ResultGroup[] = [];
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
    if (visual) {
      add('Exact duplicates', results.filter(it => it.similarity?.exact));
      add('Visually similar', results.filter(it => !it.similarity?.exact));
    } else if (usageSearch) {
      add('Recently used', results);
    } else if (term) {
      const q = term.normalize('NFC').toLowerCase();
      const fold = (s?: string) => s ? s.normalize('NFC').toLowerCase() : '';
      const tagNames = chips.filter(chip => chip.kind === 'tag').map(chip => chip.value);
      const instant: Item[] = [];
      if ((loading || searchError) && (!chips.length || (tagNames.length === chips.length && !parsed.text.trim()))) {
        sources: for (const source of [recents ?? [], cached]) {
          for (const it of source) {
            if (tagNames.length) {
              const tagged = taggedItem(it, tagNames);
              if (tagged) instant.push(tagged);
            } else if (fold(it.body).includes(q) || fold(itemTitle(it)).includes(q) ||
              it.attachments?.some(a => fold(a.filename).includes(q) || a.tags?.some(t => fold(t.name).includes(q))) ||
              it.links?.some(l => fold(l.title).includes(q) || fold(l.domain).includes(q)) ||
              it.tags?.some(t => fold(t.name).includes(q))) {
              instant.push(it);
            }
            if (instant.length === 12) break sources;
          }
        }
      }
      const unique = new Map<string, Item>();
      for (const it of [...results, ...instant]) if (!unique.has(it.id)) unique.set(it.id, it);
      add('Matches', [...unique.values()]);
    } else {
      const local = recents ?? (recentError ? cached : cached.slice(0, quickFindPageSize));
      const scoped = (rows: Hit[]) => scope ? rows.filter((hit) => hit.item.channel_slug === scope) : rows;
      const used = scoped(recall.used), opened = scoped(recall.opened);
      const shown = new Set([...used, ...opened].map((hit) => hit.item.id));
      add('Recently used', [], used);
      add('Recently opened', [], opened);
      const other = scope ? [] : remote ?? splitByDevice(local, deviceName).other;
      add('From other devices', other.filter((item) => !shown.has(item.id)));
      for (const item of other) shown.add(item.id);
      add(scope ? `Recent in #${scope}` : 'Recent items', local.filter((item) => !shown.has(item.id)));
    }
    return groups;
  });

  const groups = $derived.by(() => {
    if (!held) return liveGroups;
    const pending = searching && !usageSearch && (loading || searchError);
    if (!liveGroups.length) return pending ? held.groups : liveGroups;
    // Hold the order under the pointer, but use current items and attachments for every action.
    const previous = held.groups;
    let offset = channelHits.length;
    return liveGroups.map(group => {
      const key = (hit: Hit) => grid || group.strip || usageSearch || visual ? hit.key : hit.item.id;
      const fresh = new Map(group.hits.map(hit => [key(hit), hit]));
      const prior = previous.find(g => g.label === group.label);
      const hits = (prior?.hits ?? []).flatMap(hit => {
        const match = fresh.get(key(hit));
        fresh.delete(key(hit));
        return match ?? (pending ? hit : []);
      });
      hits.push(...fresh.values());
      const start = offset;
      offset += hits.length;
      return { ...group, start, hits };
    });
  });

  const hits = $derived(groups.flatMap((group) => group.hits));
  const swatches = $derived(resultSwatches(hits.flatMap(hit =>
    visual || hit.key.startsWith('used:') ? (hit.attachment ? [hit.attachment] : []) : matchingAttachments(hit.item, term)
  )));
  const keys = $derived([...channelHits.map((c) => `channel:${c.id}`), ...hits.map((hit) => hit.key)]);
  const index = $derived(selectedResult(keys, hits, selected));
  const active = $derived(hits[index - channelHits.length] as Hit | undefined);
  function explicitFileId(hit: Hit) {
    const restored = active?.key === hit.key && selected?.id === hit.item.id ? selected.attachmentId : undefined;
    const id = overrides[hit.key] ?? restored;
    if (id && hit.item.attachments?.some(file => file.id === id)) return id;
    return grid || hit.key.startsWith('used:') ? hit.attachment?.id : undefined;
  }
  function evidenceFor(hit: Hit) {
    return resolveQuickFindEvidence(hit.item, term, explicitFileId(hit));
  }
  function fileFor(hit: Hit) {
    return evidenceFor(hit).attachment;
  }
  const edits = useMessageEdits();
  const { drafts } = edits.editor;
  function unsaved(id: string) {
    const note = !floating && $drafts.get(edits.key(id));
    return note && !note.deleted ? note.key : undefined;
  }
  const activeDraft = $derived(active && unsaved(active.item.id));

  const activeEvidence = $derived(active && evidenceFor(active));
  const target = $derived(activeEvidence?.attachment);
  const previewFiles = $derived(active ? matchingAttachments(active.item, term) : []);
  const exportFile = $derived(target ?? (active && savedRegionFile(active.item)));
  const currentChannel = $derived(channelHits[index]);
  const waiting = $derived(searching ? loading || (indexing && !results.length) : recents === null && !recentError);
  const canWiden = $derived(Boolean(searching && !visual && (scope || unscoped !== null) && !waiting && !searchError && !keys.length));
  const showTakeColdStart = $derived(shouldShowTakeColdStartRow({
    floating,
    query,
    hasChips: chips.length > 0,
    hasVisual: Boolean(visual),
    takeOpen,
    pinning
  }));

  export function snapshot(): QuickFindState {
    const id = currentChannel ? `channel:${currentChannel.id}` : active?.item.id;
    const pending = waiting && selected?.id !== id ? selected : null;
    return {
      open: true, query, literal, scope, grid, resultCount: results.length,
      visual: visual && !(visual.source instanceof File) ? { name: visual.name, source: visual.source } : undefined,
      highlightedId: pending?.id ?? id ?? null,
      attachmentId: pending ? pending.attachmentId : target?.id
    };
  }

  function searchEverywhere() {
    immediate = true;
    scopeCleared = true;
    if (chips.some((chip) => chip.kind === 'in')) {
      query = [
        ...chips.filter((chip) => chip.kind !== 'in').map((chip) => chip.raw),
        parsed.text.trim()
      ].filter(Boolean).join(' ');
    } else if (unscoped !== null) {
      query = unscoped;
    }
    input.focus();
  }

  function togglePin() {
    panel = null;
    pinning = !pinning;
    if (!pinning) return input.focus();
    const defaultLabel = [...chips.map(f => f.label), parsed.text.trim()].filter(Boolean).join(' ');
    pinName = (defaultLabel || term).slice(0, 28) || workspace?.title || '';
    const defaults = pinViewDefaults(workspace, search, grid);
    pinMode = defaults.mode;
    pinSort = defaults.sort;
    pinDensity = defaults.density;
    includeFilters = defaults.includeFilters;
  }

  async function submitView(event: SubmitEvent) {
    event.preventDefault();
    if (busy || !pinQuery || !onPinView) return;
    const unchanged = unchangedForm(event, () => [pinName, pinQuery, pinMode, pinSort, pinDensity, includeFilters]);
    const name = pinName.trim() || pinQuery.slice(0, 32);
    const executed = rememberedQuery || search;
    busy = true;
    try {
      const base = workspace ?? workspaceState({ kind: 'lens', lens: 'everything' }, 'stream', libraryId);
      const message = await onPinView(name, pinQuery, pinnedViewState(base, {
        viewMode: pinMode, sort: pinSort, gridDensity: pinDensity, includeFilters
      }));
      rememberSearch(libraryId, executed);
      if (disposed) return;
      notify(message);
      if (!unchanged()) return;
      pinning = false;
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

  function hasFilter(kind: string, value: string) {
    return chips.some(chip => chip.kind === kind && chip.value === value);
  }

  function showFilters(event: MouseEvent, title: FilterPanel, edit = -1) {
    pendingJump.cancel();
    pinning = false;
    if (panel?.title === title && panel.edit === edit) {
      panel = null;
      input.focus();
      return;
    }
    const rect = (event.currentTarget as HTMLElement).getBoundingClientRect();
    const bounds = dialog.getBoundingClientRect();
    panel = { title, edit, left: Math.max(8, Math.min(rect.left - bounds.left, bounds.width - 312)), top: rect.bottom - bounds.top + 4 };
  }

  function apply(token: string, edit = -1) {
    const updated = toggleFilter(parsed, token, edit);
    if (updated == null) return notify('Check the filter value and try again.');
    if (edit === -2) scopeCleared = true;
    query = updated;
    panel = null;
    input.focus();
  }

  function remove(index: number) {
    query = editSearch(parsed, index);
    panel = null;
    input.focus();
  }

  function clearQuery() {
    query = '';
    visual = panel = null;
    literal = false;
    input.focus();
  }

  function typeQuery(event: Event) {
    pendingJump.cancel();
    if (event instanceof InputEvent && event.isComposing) return;
    panel = null;
    query = updateSearchText(query, parsed, input.value, event instanceof InputEvent ? event.data : null);
    if (!query.trim()) literal = false;
    if (input.value !== parsed.text) input.value = parsed.text;
  }

  function findImage(file?: File, name = file?.name || 'Image') {
    if (!file) return;
    if (!isStagedImage(file)) return notify('Choose an image to search.');
    if (!visual) clearQuery();
    immediate = true;
    visual = { name, source: file };
    input.focus();
  }

  function nestedPanelOpen(eventTarget: EventTarget | null) {
    return takeOpen || hasNestedQuickFindPanel(overlay, eventTarget, { sharing: Boolean(sharing), aroundAnchor });
  }

  function dismissQuickFind() {
    if (takeBusy || (!floating && hasActiveTakeWork(libraryId))) return;
    if (!floating) {
      closeTakeSession(libraryId);
    }
    onClose();
  }

  function openTake() {
    if (floating) return;
    pendingJump.cancel();
    menu = false;
    panel = null;
    pinning = false;
    const saved = {
      query,
      literal,
      scopeCleared,
      selected,
      scrollTop: list?.scrollTop ?? 0
    };
    takeSaved = saved;
    const matchedChannel = scope ? channels.find((c) => c.slug === scope || c.id === scope) : undefined;
    const initialScope = matchedChannel
      ? { id: matchedChannel.id, slug: matchedChannel.slug }
      : scopeId && scope
        ? { id: scopeId, slug: scope }
        : null;
    openTakeSession(libraryId, saved, initialScope);
    takeOpen = true;
  }

  function closeTake() {
    if (hasActiveTakeWork(libraryId)) return;
    takeJumpController?.abort();
    takeJumpController = null;
    const saved = closeTakeSession(libraryId) ?? takeSaved;
    takeSaved = null;
    takeOpen = false;
    takeBusy = false;
    if (saved) {
      query = saved.query;
      literal = saved.literal;
      scopeCleared = saved.scopeCleared;
      selected = saved.selected;
    }
    void tick().then(() => {
      if (disposed) return;
      if (saved && list) list.scrollTop = saved.scrollTop;
      input?.focus({ preventScroll: true });
    });
  }

  async function jumpFromTake(itemId: string, signal?: AbortSignal, isCurrent?: () => boolean) {
    if (signal?.aborted || disposed || (isCurrent && !isCurrent())) return;
    takeJumpController?.abort();
    const request = new AbortController();
    takeJumpController = request;
    const onCallerAbort = () => request.abort();
    signal?.addEventListener('abort', onCallerAbort, { once: true });
    try {
      const item = await fetchItem(itemId, request.signal);
      if (signal?.aborted || request.signal.aborted || disposed || (isCurrent && !isCurrent())) return;
      await onSelectItem(item, request);
      if (signal?.aborted || request.signal.aborted || (isCurrent && !isCurrent())) return;
      if (!disposed) {
        rememberOpened(libraryId, item.id);
      }
      closeTakeSession(libraryId);
    } finally {
      signal?.removeEventListener('abort', onCallerAbort);
      if (takeJumpController === request) {
        takeJumpController = null;
      }
    }
  }

  function handlePaste(event: ClipboardEvent) {
    if (event.defaultPrevented || pinning || nestedPanelOpen(event.target)) return;
    if (event.target !== input && event.target instanceof Element &&
      event.target.closest('input, textarea, [contenteditable="true"]')) return;
    const paste = clipboardSearch(event.clipboardData, !visual && pageIndex < 0 && !input.value.trim());
    if (!paste) return;
    event.preventDefault();
    event.stopPropagation();
    menu = false;
    panel = null;
    if (paste.kind === 'image') return findImage(paste.file, 'Clipboard image');
    immediate = true;
    literal = false;
    query = editSearch(parsed, chips.length, 'url:' + paste.url);
    input.focus();
  }

  function toggleLiteral() {
    if (pageIndex >= 0) {
      query = editSearch(parsed, pageIndex, chips[pageIndex].value).trimEnd();
    } else if (literal && normalizePageUrl(parsed.text.trim(), true)) {
      query = [...chips.map(chip => chip.raw), 'url:' + parsed.text.trim()].join(' ') + ' ';
    }
    literal = !literal;
    input.focus();
  }

  function handleDrop(e: DragEvent) {
    if (takeOpen) {
      if (e.dataTransfer?.types.includes('Files')) {
        e.preventDefault();
        e.stopPropagation();
        e.dataTransfer.dropEffect = 'none';
      }
      dropActive = false;
      return;
    }
    if (nestedPanelOpen(e.target)) return;
    if (e.type === 'dragleave') {
      if (!e.relatedTarget) dropActive = false;
      return;
    }
    if (!e.dataTransfer?.types.includes('Files')) return;
    e.stopPropagation();
    e.preventDefault();
    dropActive = e.type !== 'drop' && !shouldIgnoreFileDrop(e);
    if (e.type === 'drop') {
      if (!shouldIgnoreFileDrop(e)) findImage(e.dataTransfer.files[0]);
    } else e.dataTransfer.dropEffect = dropActive ? 'copy' : 'none';
  }

  function trackInteraction(e: Event) {
    if (takeOpen) return;
    if (e.type === 'pointerdown' || e.target !== input) pendingJump.cancel();
    if (panel && e.target instanceof Element && !e.target.closest('[data-filter-menu],[data-filter-trigger]')) panel = null;
  }

  async function perform(run: Action['run'], event?: MouseEvent) {
    if (busy) return;
    busy = true;
    menu = false;
    input.focus();
    try {
      await run(event);
    } catch (err) {
      notify(err instanceof Error ? err.message : String(err));
    } finally {
      busy = false;
    }
  }

  function remember(hit: Hit, file?: Attachment) {
    rememberOpened(libraryId, hit.item.id, file?.id);
    rememberSearch(libraryId, rememberedQuery);
    memoryRevision++;
  }

  async function jump(hit?: Hit, channel?: Channel) {
    if (dragging) return;
    rememberSearch(libraryId, rememberedQuery);
    if (hit) {
      const evidence = evidenceFor(hit);
      selected = { key: hit.key, id: hit.item.id, attachmentId: evidence.attachment?.id };
      const request = pendingJump.start();
      const dispatched: Item = { ...hit.item, match_context: evidence.match };
      await onSelectItem(dispatched, request, evidence.target);
      if (!request.signal.aborted && !disposed) {
        rememberOpened(libraryId, hit.item.id, evidence.attachment?.id);
      }
    } else if (channel) {
      selected = { id: `channel:${channel.id}` };
      await onSelectChannel(channel.slug);
    }
  }

  async function copied(event: MouseEvent | undefined, hit: Hit, text?: string, file?: Attachment) {
    const done = copyFeedback(event ?? list.querySelector('[aria-selected="true"]'));
    const message = file ? await copyAttachments([file])
      : text && await copyTextWithFallback(text) ? 'Copied to clipboard' : '';
    if (!message) throw new Error('Copy failed');
    finishReuse();
    if (!file) recordUsage('copy', hit.item.id, undefined, libraryId);
    rememberSearch(libraryId, rememberedQuery);
    memoryRevision++;
    if (disposed) return;
    if (floating) onClose();
    else {
      const notice = copyResultToast(message);
      done(notice ?? undefined);
      if (notice) notify(notice);
    }
  }

  async function save(file: Attachment) {
    if (file.source_offline) throw new Error('Linked source is offline');
    const path = await saveAttachmentToDownloads(file);
    rememberSearch(libraryId, rememberedQuery);
    notify(`${path ? 'Saved' : 'Downloading'} ${file.filename}`);
  }

  async function addToShelf(hit: Hit, file?: Attachment) {
    const { added } = await shelf.add([shelfEntry(hit.item, file)]);
    rememberSearch(libraryId, rememberedQuery);
    if (!disposed) {
      notify(addedMessage(added, 1));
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
    const link = matchedLink(item);
    const url = link?.canonical_url || link?.url;
    const text = articleSource(link) || link?.description || item.body?.trim();
    if (file && !file.source_offline) {
      options.push({
        label: file.kind === 'image' ? 'Copy Image' : native ? 'Copy File' : 'Copy File Link',
        icon: 'copy', run: (e) => copied(e, hit, undefined, file)
      });
    }
    if (!file && url) options.push({ label: 'Copy Link', icon: 'link', run: (e) => copied(e, hit, url) });
    if (!file && text && text !== url) options.push({
      label: 'Copy Text', icon: 'file-text', run: (e) => copied(e, hit, copyableText(item.body, link))
    });
    if (options.length) options[0].shortcut = `${mod}C`;
    if (file && !file.source_offline) {
      options.push({ label: 'Save to Downloads', icon: 'download', shortcut: `${mod}D`, run: () => save(file) });
      if (selectedFile?.kind === 'image') options.push({ label: 'More like this', icon: 'image', run: () => {
        clearQuery();
        visual = { name: selectedFile.filename, source: selectedFile.id };
      } });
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
        finishReuse();
        recordUsage('copy', item.id, selectedFile?.id, libraryId);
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
  $effect(() => {
    if (!reuseHint && primaryCopy && firstRun.reuse(hits)) reuseHint = true;
  });

  function finishReuse() {
    firstRun.finish();
    reuseHint = false;
  }

  const actionTarget = $derived([active?.item.id, exportFile?.id, ...actions.map(action => action.label)].join(':'));
  let openedFor = '';
  $effect(() => {
    if (menu && openedFor !== actionTarget) menu = false;
  });

  function showResult(next: number) {
    list.querySelector<HTMLElement>(`[data-qf-idx="${next}"]`)?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }

  let revealed = '';
  $effect(() => {
    const next = index;
    const key = keys[next];
    if (!held && selected && key !== revealed && (selected.id === active?.item.id || selected.id === key)) showResult(next);
    revealed = key;
  });

  function point(e: PointerEvent, next: number) {
    if (menu || e.pointerType === 'touch' || (pointer && Math.hypot(e.clientX - pointer.x, e.clientY - pointer.y) < 3)) return;
    pointer = { x: e.clientX, y: e.clientY };
    if (held && next === index) return;
    held = { channels: channelHits, groups };
    pick(next);
  }

  function pick(index: number, scroll = false) {
    if (!keys.length || menu) return;
    const next = (index + keys.length) % keys.length;
    const hit = hits[next - channelHits.length];
    selected = { key: keys[next], id: hit?.item.id ?? keys[next], attachmentId: hit && fileFor(hit)?.id };
    if (scroll) showResult(next);
  }

  function stepVertical(direction: number) {
    if (!grid) return pick(index + direction, true);
    const rows = Array.from(list.querySelectorAll<HTMLElement>('[data-qf-idx]'));
    const closest = gridNeighbor(rows, index, direction);
    pick(closest ?? (direction > 0 ? 0 : keys.length - 1), true);
  }

  function startDrag(e: PointerEvent, hit: Hit, file?: Attachment) {
    dragging = false;
    held = { channels: channelHits, groups };
    selected = { key: hit.key, id: hit.item.id, attachmentId: file?.id };
    if (native && !file?.source_offline) {
      beginNativePointerDrag(e, () => file ? [file] : itemDragFiles({ ...hit.item, attachments: [] }), {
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
    setBrowserAttachmentDragData(e, file ? [file] : itemDragFiles({ ...item, attachments: [] }));
    rememberSearch(libraryId, search);
    if (!file && e.dataTransfer) {
      if (item.body) e.dataTransfer.setData('text/plain', item.body);
      const url = matchedLink(item)?.url;
      if (url) e.dataTransfer.setData('text/uri-list', url);
    }
  }

  function selectAttachment(file: Attachment, refocus = true) {
    if (!active) return;
    if (grid) {
      const tile = hits.find((hit) => hit.item.id === active?.item.id && hit.attachment?.id === file.id);
      if (tile) {
        pick(keys.indexOf(tile.key), true);
        if (refocus) input.focus();
        return;
      }
    }
    overrides[active.key] = file.id;
    if (refocus) input.focus();
  }

  function toggleGrid() {
    const id = active?.item.id;
    const file = target;
    held = undefined;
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

  function imageActions(e: MouseEvent, hit?: Hit) {
    if (e.shiftKey || !hit || fileFor(hit)?.kind !== 'image' || hit.item._queued) return;
    e.preventDefault();
    e.stopPropagation();
    selected = { key: hit.key, id: hit.item.id, attachmentId: fileFor(hit)?.id };
    menu = false;
    toggleActions();
  }

  function moveAction(next: number) {
    actionIndex = (next + actions.length) % actions.length;
    dialog.querySelector<HTMLElement>(`[data-action="${actionIndex}"]`)?.scrollIntoView({ block: 'nearest' });
  }

  function keydown(e: KeyboardEvent) {
    if (nestedPanelOpen(e.target)) {
      pendingJump.cancel();
      return;
    }
    if (!['Enter', 'Meta', 'Control', 'Shift', 'Alt'].includes(e.key)) pendingJump.cancel();
    if (isCompositionKey(e) || e.defaultPrevented) return;
    dragging = false;
    const command = e.metaKey || e.ctrlKey;
    const key = e.key.toLowerCase();
    const handled = () => { e.preventDefault(); e.stopPropagation(); };
    if (e.key === 'Escape') {
      dismissLayer(e, [
        panel && (() => { panel = null; input.focus(); }),
        menu && toggleActions,
        pinning && (() => { pinning = false; input.focus(); }),
        dismissQuickFind
      ]);
      return;
    }
    if (panel || (pinning && !menu) || e.target instanceof HTMLVideoElement) return;
    if (e.target === input ? queryOwnsKey(e, isMacPlatform, menu && !!active) : isEditing(e)) return;
    if (command && key === 'c' && ((e.target === input && input.selectionStart !== input.selectionEnd) || window.getSelection()?.toString())) return;
    if (command && !e.altKey && e.shiftKey && key === 's' && active && !menu) {
      handled();
      if (!e.repeat) void perform(() => addToShelf(active!, target));
      return;
    }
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
    } else if (e.key === 'Backspace' && e.target === input && !input.selectionStart && !input.selectionEnd && (chips.length || visual || scope)) {
      handled();
      if (chips.length) remove(chips.length - 1);
      else if (visual) visual = null;
      else scopeCleared = true;
    } else if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && !command && !e.altKey && !e.shiftKey) {
      handled();
      held = undefined;
      stepVertical(e.key === 'ArrowDown' ? 1 : -1);
    } else if ((e.key === 'ArrowLeft' || e.key === 'ArrowRight') && !command && !e.shiftKey) {
      const dir = e.key === 'ArrowRight' ? 1 : -1;
      const files = previewFiles;
      if (altArrowStep(e, 'horizontal') && target && files.length > 1) {
        handled();
        const idx = files.findIndex((file) => file.id === target?.id);
        selectAttachment(files[(idx + dir + files.length) % files.length], false);
      } else if (!e.altKey && (e.target !== input || !parsed.text) && (grid || active?.key.startsWith('used:'))) {
        handled();
        held = undefined;
        pick(index + dir, true);
      }
    } else if (command && e.key === 'Enter' && hasMore) {
      handled();
      loadMore();
    } else if (e.key === 'Enter' && (e.target === input || e.target === document.body)) {
      handled();
      if (searchError && !keys.length) retrySearch();
      else if (canWiden) searchEverywhere();
      else if (searching && waiting && !currentChannel && !results.length) pendingJump.queue();
      else void perform(() => jump(active, currentChannel));
    }
  }

  onMount(() => {
    if (!floating) markQuickFindMounted(libraryId);
    if (!takeOpen) autofocus(input, 'end');
    void syncUsage(libraryId);
    const refreshMemory = () => memoryRevision++;
    const syncReuse = (event: StorageEvent) => {
      if (event.key === firstRunKey && firstRun.finished()) reuseHint = false;
    };
    const stopWatchingDrags = onFileDragStarted(files => {
      if (files.some(file => hits.some(hit => hit.item.id === file.item_id))) finishReuse();
    });
    window.addEventListener('storage', syncReuse);
    window.addEventListener('keydown', keydown, true);
    window.addEventListener('paste', handlePaste, true);
    window.addEventListener('storage', refreshMemory);
    window.addEventListener(usageChanged, refreshMemory);
    window.addEventListener('focus', refreshMemory);
    window.addEventListener('online', refreshMemory);
    window.addEventListener('dragend', refreshMemory);
    window.addEventListener('pointerdown', trackInteraction, true);
    window.addEventListener('focusin', trackInteraction, true);
    const dragEvents = ['dragenter', 'dragover', 'dragleave', 'drop'] as const;
    for (const name of dragEvents) window.addEventListener(name, handleDrop, true);
    return () => {
      disposed = true;
      if (!floating) scheduleQuickFindUnmount(libraryId);
      pendingJump.cancel();
      takeJumpController?.abort();
      takeJumpController = null;
      clearTimeout(noticeTimer);
      stopWatchingDrags();
      window.removeEventListener('storage', syncReuse);
      window.removeEventListener('keydown', keydown, true);
      window.removeEventListener('paste', handlePaste, true);
      window.removeEventListener('storage', refreshMemory);
      window.removeEventListener(usageChanged, refreshMemory);
      window.removeEventListener('focus', refreshMemory);
      window.removeEventListener('online', refreshMemory);
      window.removeEventListener('dragend', refreshMemory);
      window.removeEventListener('pointerdown', trackInteraction, true);
      window.removeEventListener('focusin', trackInteraction, true);
      for (const name of dragEvents) window.removeEventListener(name, handleDrop, true);
    };
  });
</script>

<div bind:this={overlay} use:fitViewport class="overlay" class:floating role="dialog" aria-label="Quick Find" aria-modal="true" data-history-overlay>
  {#if !floating}<button use:overlayDrag class="backdrop" aria-label="Dismiss Quick Find" onclick={dismissQuickFind}></button>{/if}
  <div data-wzyrm-part="quick-find" bind:this={dialog} bind:clientHeight={dialogHeight} class="quick-find" class:compact class:short tabindex="-1" use:focusPanel>
    {#if takeOpen && !floating}
      <TakePanel
        {libraryId}
        {channels}
        initialScopeChannelId={scopeId}
        initialScopeChannelSlug={scope}
        {status}
        onBack={closeTake}
        onJumpToPost={jumpFromTake}
      />
    {/if}
    <div class="qf-shell" hidden={takeOpen} inert={takeOpen}>
    <div class="searchbar" data-tauri-drag-region>
      <Icon name="search" size={17}/>
      <div class="query">
        {#if scope}
          <span class="chip">
            <button data-filter-trigger aria-label={`Edit channel #${scope}`} onclick={(e) => showFilters(e, 'Where', -2)}>In #{scope}</button>
            <button aria-label="Remove channel scope" onclick={() => { scopeCleared = true; input.focus(); }}><Icon name="x" size={12} /></button>
          </span>
        {/if}
        {#if visual}
          <span class="chip">
            <button title="Choose another image" onclick={() => picker.click()}><Icon name="image" size={14} />Similar to <span>{visual.name}</span></button>
            <button aria-label="Remove reference image" onclick={() => { visual = null; input.focus(); }}><Icon name="x" size={12} /></button>
          </span>
        {/if}
        {#each chips as chip, n}
          <span class="chip" data-filter={chip.kind}>
            <button data-filter-trigger aria-label={'Edit ' + chip.label} aria-expanded={panel?.edit === n} title={chip.kind === 'url' ? chip.value : undefined}
              onclick={(e) => showFilters(e, panelFor[chip.kind], n)}>
              {#if chip.kind === 'url'}<Icon name="link" size={14} />{/if}
              {#if chip.kind === 'color'}<span class="dot" style:background-color={chip.value}></span>{/if}
              <span>{chip.label}</span>
            </button>
            <button aria-label={'Remove ' + chip.label} onclick={() => remove(n)}><Icon name="x" size={12} /></button>
          </span>
        {/each}
        <input
          bind:this={input} value={parsed.text} oninput={typeQuery} oncompositionend={typeQuery}
          data-wzyrm-part="search-input"
          role="combobox" aria-label="Quick Find" aria-expanded="true" aria-controls="qf-results"
          aria-activedescendant={menu ? `qf-action-${actionIndex}` : keys.length ? `qf-result-${index}` : undefined}
          autocomplete="off" spellcheck="false"
          placeholder={scope ? `Find in #${scope}` : chips.length || visual ? 'Add words' : 'Find anything or drop an image'}
        />
      </div>
      {#if literal || pageIndex >= 0 || chips.some(c => c.natural)}
        <button class="literal" onclick={toggleLiteral}>{literal ? 'Use filters' : 'Search literally'}</button>
      {/if}
      {#if searching}
        <button class="tool" aria-label="Clear query" onclick={clearQuery}><Icon name="x" size={14} /></button>
      {/if}
      <input type="file" hidden accept="image/*" bind:this={picker}
        onchange={() => { findImage(picker.files?.[0]); picker.value = ''; }} />
      <button class="tool" title="Find by image" aria-label="Find by image" onclick={() => picker.click()}><Icon name="image" /></button>
      {#if onPinView && pinQuery && !visual}
        <button class="tool" title={search ? 'Pin view' : 'Pin current workspace'} aria-label="Pin view" aria-pressed={pinning}
          onclick={togglePin}>
          <Icon name="bookmark" />
        </button>
      {/if}
      <button class="tool" aria-label="Search filters" title="Search filters" aria-pressed={filters} onclick={() => {
        pinning = false;
        showFilterBar = !filters;
        input.focus();
      }}><Icon name="filter" /></button>
      <button class="tool" aria-label={grid ? 'List view' : 'Grid view'} title={grid ? 'List view' : 'Grid view'} onclick={toggleGrid}>
        <Icon name={grid ? 'list' : 'grid'} />
      </button>
      {#if short && active}
        <button class="tool" aria-label="Actions" aria-haspopup="menu" aria-expanded={menu} onclick={toggleActions}>
          <Icon name="menu" />
        </button>
      {/if}
      <button class="tool close" aria-label="Close Quick Find" title="Close (Esc)" onclick={dismissQuickFind}>
        <Icon name="x" /><kbd>Esc</kbd>
      </button>
    </div>
    {#if filters && !pinning}
      <div class="filterbar">
        <div class="filter-row primary">
          {#each types as type}
            <button aria-pressed={hasFilter('type', type)} onclick={() => apply('type:' + type)}>
              <Icon name={type === 'audio' ? 'music' : type} size={14} />{typeLabels[type]}
            </button>
          {/each}
          <button data-filter-trigger aria-expanded={panel?.title === 'More'} onclick={(e) => showFilters(e, 'More')}>
            More <Icon name="chevron-down" size={12} />
          </button>
        </div>
        <div class="filter-row">
          {#each attributes as title}
            <button data-filter-trigger aria-expanded={panel?.title === title} onclick={(e) => showFilters(e, title)}>
              {title}<Icon name="chevron-down" size={12} />
            </button>
          {/each}
        </div>
        {#if imageFilters}
          <div class="filter-row shapes">
            {#each orientations as orientation}
              <button aria-pressed={hasFilter('orient', orientation)} onclick={() => apply('orient:' + orientation)}>{capitalize(orientation)}</button>
            {/each}
            <button aria-pressed={hasFilter('is', 'screenshot')} onclick={() => apply('is:screenshot')}>Screenshot</button>
          </div>
        {/if}
        {#if swatches.length}
          <div class="swatches" role="group" aria-label="Colors in results">
            {#each swatches as hex (hex)}
              <button aria-label={`Filter by color ${hex}`} title={`Filter by ${hex}`} aria-pressed={hasFilter('color', hex)} onclick={() => apply('color:' + hex)}>
                <span class="dot" style:background-color={hex}></span>
              </button>
            {/each}
          </div>
        {/if}
      </div>
    {/if}
    {#if panel}
      {#key panel}
        <SearchFilterMenu {channels} {tags} {devices} {usageSearch} panel={panel.title} edit={chips[panel.edit]}
          left={panel.left} top={panel.top} active={hasFilter} apply={(token) => apply(token, panel?.edit)} />
      {/key}
    {/if}
    {#if dropActive}
      <div class="drop-zone" role="status"><Icon name="image" size={18} />Find duplicates and similar images</div>
    {/if}
    {#if pinning && onPinView && pinQuery}
      <form class="filters pin" onsubmit={submitView}>
        <input use:autofocus={'select'} bind:value={pinName} aria-label="View name" placeholder="View name" />
        <select aria-label="View layout" bind:value={pinMode}>
          <option value="stream">Stream</option>
          <option value="grid">Grid</option>
          <option value="list">List</option>
          <option value="semantic">Semantic</option>
        </select>
        <select aria-label="Sort view" bind:value={pinSort}>
          {#if pinColumnSort}
            <option value="column">{pinColumnSort}</option>
          {/if}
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
    {:else if !searching && searches.length}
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
    {#if showTakeColdStart}
      <button type="button" class="take-entry" data-take-cold-start onclick={openTake}>
        <Icon name="file" size={14} />
        <span>Find files saved with this…</span>
        <span class="take-entry-hint">Choose one file</span>
      </button>
    {/if}
    <div class="workspace">
      <div id="qf-results" bind:this={list} bind:contentRect={resultBounds}
        role="listbox" tabindex="-1" aria-label="Quick Find results" class="results" aria-busy={waiting || loadingMore}
        onscroll={scrollResults} onpointerleave={() => { held = undefined; pointer = undefined; }} onwheel={() => held = undefined}>
        {#if channelHits.length}
          <h3>Channels</h3>
          {#each channelHits as ch, n (ch.id)}
            <button role="option" id={`qf-result-${n}`} aria-selected={index === n} tabindex="-1" data-qf-idx={n}
              data-wzyrm-part="search-result"
              class="result channel" onpointermove={(e) => point(e, n)} onclick={() => perform(() => jump(undefined, ch))}>
              <ChannelSymbol channel={ch} size={15} /> {ch.name}
            </button>
          {/each}
        {/if}
        {#each groups as group (group.label)}
          <h3>{group.label}
            {#if group.strip && group.label === 'Recently used'}
              <button class="all-uses" onclick={() => apply('used:true')}>Show all</button>
            {/if}
          </h3>
          <div class:tiles={grid && !group.strip} class:strip={group.strip}
            class:matches={!!term && !visual && (!usageSearch || group.hits.some(hit => hit.item.match_context))}>
            {#each group.hits as hit, n (hit.key)}
              {@const item = hit.item}
              {@const evidence = evidenceFor(hit)}
              {@const file = evidence.attachment}
              {@const title = itemTitle(item, file)}
              {@const match = evidence.match}
              {@const domain = !file && (evidence.link ?? matchedLink(item))?.domain}
              {@const use = item.last_used}
              {@const usage = use && formatUsage(use)}
              {@const i = group.start + n}
              {@const detailed = grid || group.strip || visual || usageSearch || n < detailedRows || i === index}
              <button
                id={`qf-result-${i}`} data-qf-idx={i} data-item-id={item.id} data-attachment-id={file?.id}
                data-wzyrm-part="search-result"
                role="option" aria-selected={i === index} aria-label={usage ? title + ', ' + usage : title} tabindex="-1"
                aria-describedby={match && !group.strip ? (match.snippet ? `qf-label-${i} qf-snippet-${i}` : `qf-label-${i}`) : undefined}
                class="result" class:can-drag={!item._queued && !file?.source_offline}
                title={use ? [title, usage, use.source_device, formatTimeExact(use.used_at)].filter(Boolean).join(' · ') : group.strip || grid ? title : undefined}
                draggable={!native && !item._queued && !file?.source_offline}
                onpointermove={(e) => point(e, i)}
                onpointerenter={() => { if (native && file) prewarmDragAttachments([file], { eager: true }); }}
                onpointerdown={(e) => startDrag(e, hit, file)}
                ondragstart={(e) => browserDrag(e, item, file)}
                ondragend={() => dragging = false}
                oncontextmenu={(e) => imageActions(e, hit)}
                onclick={() => perform(() => jump(hit))}
              >
                {#if !detailed}
                  <span class="result-text">
                    <span class="result-title">{title}</span>
                    {#if match}
                      <span hidden id={`qf-label-${i}`}>{match.label}</span>
                      {#if match.snippet}<span hidden id={`qf-snippet-${i}`}>{match.snippet}</span>{/if}
                    {/if}
                  </span>
                {:else}
                  <span class="thumb"><AssetThumbnail {item} attachment={file} size={group.strip || grid ? 44 : 36} fill={grid || group.strip} /></span>
                  {#if !group.strip}
                    {@const parts = highlightTerms.length ? highlightTitleParts(title, highlightTerms) : [title]}
                    <span class="result-text">
                      <span class="result-title">{#each parts as part, p}{#if p % 2}<mark class="qf-mark">{part}</mark>{:else}{part}{/if}{/each}</span>
                      <span class="details">
                        {#if unsaved(item.id)}<span class="source">Unsaved edit</span>{/if}
                        {#if usage}<span class="source usage">{usage}</span>{/if}
                        {#if match}<span id={`qf-label-${i}`} class="source">{match.label}</span>{/if}
                        {#if item.channel_slug && match?.source !== 'body'}<span>#{item.channel_slug}</span>{/if}
                        {#if group.label === 'From other devices'}<span>{item.source_device}</span>{/if}
                        {#if use}
                          {#if use.source_device}<span>{use.source_device}</span>{/if}
                        {:else}
                          <span title={formatTimeExact(item.created_at)}>{formatRelativeDate(item.created_at)}</span>
                        {/if}
                        {#if file}<span>{formatBytes(file.size_bytes)}</span>
                        {:else if item.metadata?.kind === 'tab_dump'}<span>Tab dump</span>
                        {:else if domain}<span>{domain}</span>{/if}
                      </span>
                      {#if match?.snippet}
                        <span id={`qf-snippet-${i}`} class="excerpt" data-source={match.source}>
                          {#each matchParts(match) as part, p}{#if p % 2}<mark class="qf-mark">{part}</mark>{:else}{part}{/if}{/each}
                        </span>
                      {/if}
                    </span>
                    {#if !grid && file}
                      {@const count = item.matched_attachment_ids?.length || item.attachments?.length || 0}
                      {#if count > 1}<span class="count">{count} files</span>{/if}
                      <Icon name={file.source_offline ? 'wifi-off' : 'grip'} size={14} />
                    {/if}
                  {/if}
                {/if}
              </button>
            {/each}
          </div>
        {/each}
        {#if searchError}
          <div class="empty">
            <p role="status">{searchError}</p>
            <button type="button" class="widen" onclick={() => retrySearch()}>Retry</button>
          </div>
        {:else if !searching && recentError}
          <p class="empty" role="status">Couldn’t reach the hub. Showing available items.</p>
        {:else if canWiden}
          <div class="empty">
            <p role="status">No matches in this channel.</p>
            <button class="widen" aria-label="Search everywhere" onclick={searchEverywhere}>
              <Icon name="search" size={14} /> Search everywhere <kbd>Enter</kbd>
            </button>
          </div>
        {:else if !keys.length}
          <p class="empty" role="status">{waiting ? 'Searching…' : visual ? 'No similar images found.' : term ? 'No matches. Try a filename or a #tag.' : 'No recent items.'}</p>
        {/if}
      </div>
      {#if searching && !searchError && (keys.length || total)}
        <div class="result-page">
          <span role="status">
            {#if waiting}Searching…
            {:else if moreError}Couldn’t load more results.
            {:else if total != null}
              Showing {results.length.toLocaleString()} of {total.toLocaleString()} {total === 1 ? 'result' : 'results'}
            {:else}{results.length.toLocaleString()} results{/if}
          </span>
          {#if hasMore && !waiting}
            <button type="button" aria-controls="qf-results" aria-keyshortcuts="Control+Enter Meta+Enter" disabled={loadingMore}
              title={`Show more results (${mod}Enter)`} onclick={() => loadMore()}>
              {loadingMore ? 'Loading…' : moreError ? 'Retry' : 'Show more results'}
            </button>
          {/if}
        </div>
      {/if}
      <div class="preview" role="group" aria-label="Preview"
        oncontextmenu={(e) => { if (e.target instanceof HTMLImageElement && !e.target.closest('button')) imageActions(e, active); }}>
        {#if active && !aroundAnchor}
          {#key active.key}
            <AssetPreview item={{ ...active.item, attachments: previewFiles }} attachment={target} onSelect={selectAttachment} onError={notify}
              onDownload={(file) => perform(() => save(file))} />
          {/key}
        {:else if currentChannel}
          <div class="channel-detail"><ChannelSymbol channel={currentChannel} size={18} /> {currentChannel.name}</div>
        {:else}
          <div class="channel-detail"><Icon name="search" size={18} /></div>
        {/if}
      </div>
    </div>
    {#if reuseHint && primaryCopy}
      <div class="reuse-hint" data-reuse-hint>
        <span>Drag a result into another app, or press <kbd>{mod}C</kbd> to copy it.</span>
        <button type="button" aria-label="Dismiss reuse hint" onclick={() => { finishReuse(); input.focus(); }}>
          <Icon name="x" size={14} />
        </button>
      </div>
    {/if}
    <div class="footer" data-tauri-drag-region>
      <span class="message" role="status">{notice || (busy ? 'Working…' : indexing ? 'Indexing older images…' : '')}</span>
      {#if !short && !notice && !busy && keys.length}
        {#if activeDraft && !takeBusy}
          <button onclick={() => {
            if (!activeDraft || hasActiveTakeWork(libraryId)) return;
            const key = activeDraft;
            dismissQuickFind();
            void tick().then(() => edits.resume(key));
          }}><Icon name="pencil" size={13} /> Resume edit</button>
        {:else}
          <button class="jump" onclick={() => perform(() => jump(active, currentChannel))}><kbd>Enter</kbd> Jump</button>
        {/if}
        {#if primaryCopy}
          <button onclick={(e) => primaryCopy && perform(primaryCopy.run, e)} title={primaryCopy.label}><kbd>{mod}C</kbd> {primaryCopy.label}</button>
        {/if}
        {#if exportFile && !exportFile.source_offline}
          <button class="save" onclick={() => perform(() => save(exportFile!))}><kbd>{mod}D</kbd> Save</button>
        {/if}
      {/if}
      {#if active && !short}
        <button title="Add to Shelf (Cmd/Ctrl+Shift+S)" aria-label="Add to Shelf" aria-keyshortcuts="Control+Shift+S Meta+Shift+S" onclick={() => active && perform(() => addToShelf(active!, target))}>
          <Icon name="layers" size={14} /> <span class="hidden sm:inline">Shelf</span>
        </button>
        <button class="actions" aria-haspopup="menu" aria-expanded={menu} onclick={toggleActions}><Icon name="menu" size={14} /> Actions <kbd>{mod}J</kbd></button>
      {/if}
    </div>
    {#if menu && active}
      <button use:overlayDrag class="backdrop" aria-label="Close actions" onclick={toggleActions}></button>
      <div class="menu" role="menu" aria-label="Item actions">
        {#each actions as action, n (action.label)}
          <button role="menuitem" tabindex="-1" id={`qf-action-${n}`} data-action={n}
            class:current={actionIndex === n}
            onpointermove={() => actionIndex = n}
            onclick={(e) => perform(action.run, e)}>
            <Icon name={action.icon} size={14} /> {action.label}
            {#if action.shortcut}<kbd>{action.shortcut}</kbd>{/if}
          </button>
        {/each}
      </div>
    {/if}
    </div>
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
      await onSelectItem(item, pendingJump.start());
    }}
  />
{/if}

{#if sharing}
  <ShareDialog targets={sharing} {status} onClose={() => { sharing = null; input.focus(); }}
    onSent={() => notify('Sent to your devices')} onCopied={() => floating ? onClose() : notify('24h link copied')} />
{/if}

<style>
  .overlay {
    --gap: 16px;
    position: fixed;
    inset: 0;
    z-index: 70;
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: minmax(0, 1fr);
    place-items: center;
    background: var(--bg-overlay);
    padding: max(var(--gap), var(--safe-top)) max(var(--gap), var(--safe-right))
      max(var(--gap), var(--safe-bottom)) max(var(--gap), var(--safe-left));
    color: var(--ink-primary);
  }
  .backdrop { position: absolute; inset: 0; cursor: default; }
  .quick-find {
    position: relative;
    display: flex;
    flex-direction: column;
    width: min(920px, 100%);
    height: min(646px, 86vh);
    max-height: 100%;
    overflow: hidden;
    border-radius: var(--radius-overlay);
    border: 1px solid var(--border-subtle);
    background: var(--bg-elevated);
    box-shadow: var(--shadow-popover);
  }
  .qf-shell {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
  }
  .qf-shell[hidden] {
    display: none;
  }
  .quick-find button.take-entry {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    padding: 7px 14px;
    border-radius: 0;
    border-bottom: 1px solid var(--border-hairline);
    background: transparent;
    color: var(--ink-secondary);
    font-size: 12.5px;
    text-align: left;
    flex-shrink: 0;
    transition: background-color 120ms ease, color 120ms ease;
  }
  .quick-find button.take-entry:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }
  .take-entry-hint {
    margin-left: auto;
    font-size: 11.5px;
    color: var(--ink-muted);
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
  .tool.close :global(svg) { display: none; }
  .query { display: flex; align-items: center; gap: 4px; flex: 1; min-width: 0; flex-wrap: wrap; max-height: 108px; overflow-y: auto; }
  .query input { flex: 1 1 100px; }
  .chip { display: inline-flex; min-width: 0; max-width: 100%; font-size: 12px; border-radius: var(--radius-control); color: var(--ink-primary); background: var(--bg-selected); }
  .chip button { min-width: 0; height: 26px; padding: 0 4px; }
  .chip button:first-child { padding-left: 8px; }
  .chip button:last-child { color: var(--ink-secondary); padding-right: 6px; flex: none; }
  .chip span:not(.dot) { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .chip button:hover { color: var(--accent); background: var(--accent-soft); }
  .literal { padding: 5px 6px; font-size: 12px; color: var(--accent); }
  .literal:hover { text-decoration: underline; }
  .filterbar {
    display: grid;
    grid-template-columns: minmax(0,1fr) auto;
    padding: 6px 12px;
    row-gap: 2px;
    font-size: 12px;
    flex: none;
    border-bottom: 1px solid var(--border-hairline);
    color: var(--ink-secondary);
  }
  .filter-row, .swatches { display: flex; align-items: center; overflow-x: auto; scrollbar-width: none; }
  .filter-row { grid-column: 1; gap: 4px; }
  .quick-find .filterbar .filter-row { border-bottom-color: transparent; }
  .quick-find .filter-row button { padding: 5px 8px; gap: 4px; flex: none; }
  .primary { grid-column: 1 / -1; font-weight: 500; color: var(--ink-primary); }
  .filter-row button:hover, .filter-row button[aria-expanded="true"] { background: var(--bg-hover); color: var(--ink-primary); }
  .filter-row button[aria-pressed="true"], .tool[aria-pressed="true"] { background: var(--accent-soft); color: var(--accent); }
  .swatches { grid-column: 2; grid-row: 2; padding: 1px 2px; }
  .swatches button { padding: 4px; }
  .dot { width: 15px; height: 15px; border-radius: 50%; border: 1px solid var(--sample-edge); background-clip: border-box; flex: none; }
  .chip .dot { width: 12px; height: 12px; }
  .swatches button:hover .dot, .swatches button[aria-pressed="true"] .dot { outline: 1px solid var(--accent); outline-offset: 2px; }
  .drop-zone {
    position: absolute; inset: 6px; z-index: 3;
    background: var(--bg-elevated); border: 2px dashed var(--accent-border); border-radius: var(--radius-card);
    display: flex; justify-content: center; align-items: center; gap: 8px; font-size: 14px; pointer-events: none;
  }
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
  .workspace { display: grid; grid-template-columns: minmax(0, 1.08fr) minmax(0, 1fr); grid-template-rows: minmax(0, 1fr) auto; flex: 1; min-height: 0; }
  .workspace > .preview { grid-row: 1 / 3; grid-column: 2; }
  .result-page {
    display: flex; align-items: center; justify-content: space-between; gap: 4px; flex-wrap: wrap;
    border-top: 1px solid var(--border-hairline); padding: 4px 8px 4px 14px; min-height: 35px;
    color: var(--ink-secondary); font-size: 11.5px; font-variant-numeric: tabular-nums;
  }
  .result-page button { color: var(--accent); font-weight: 500; padding: 5px 6px; }
  .result-page button:hover { background: var(--bg-hover); }
  .results { padding: 0 6px 8px; overflow: auto; min-width: 0; scrollbar-gutter: stable; }
  .results h3 { color: var(--ink-muted); font-weight: 500; font-size: 11.5px; padding: 10px 9px 5px; }
  .all-uses { margin-left: 8px; color: var(--accent); }
  .all-uses:hover { text-decoration: underline; }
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
  .thumb { display: block; flex: none; width: 36px; height: 36px; }
  .result-text { flex: 1; min-width: 0; }
  .results > div:not(.strip, .tiles) .result-text { height: 37px; }
  .results > .matches:not(.tiles) .result-text { height: 75px; }
  .channel { height: 34px; overflow: hidden; white-space: nowrap; }
  .result-title { color: var(--ink-primary); }
  .details { display: flex; gap: 9px; margin-top: 3px; font: 11px/1.35 var(--font-mono); font-variant-numeric: tabular-nums; }
  .source { flex-shrink: 0; color: var(--ink-primary); font: 500 11.5px/1.35 var(--font-sans); }
  .source.usage { font: inherit; }
  .excerpt { display: -webkit-box; overflow: hidden; -webkit-box-orient: vertical; -webkit-line-clamp: 2; line-clamp: 2; overflow-wrap: anywhere; margin-top: 3px; font-size: 12px; line-height: 1.45; }
  .tiles { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(116px, 100%), 1fr)); gap: 4px; }
  .tiles button.result { flex-direction: column; padding: 4px; gap: 4px; }
  .tiles .thumb { width: 100%; height: auto; aspect-ratio: 1.25; min-height: 0; overflow: hidden; border-radius: var(--radius-card); }
  .tiles .result-text { width: 100%; font-size: 11.5px; padding: 0 3px; }
  .tiles.matches .result-text { flex: none; height: 73px; }
  .tiles .details:not(:has(.source)), .tiles .details span:not(.source) { display: none; }
  .tiles .result[aria-selected="true"], .strip .result[aria-selected="true"] { outline: 2px solid var(--accent); outline-offset: -2px; }
  .strip { display: flex; gap: 4px; overflow-x: auto; padding: 0 4px 3px; }
  .strip button.result { width: auto; padding: 4px; }
  .strip .thumb { width: 44px; height: 44px; }
  .preview { min-height: 0; min-width: 0; border-left: 1px solid var(--border-hairline); }
  .empty, .channel-detail { padding: 40px 12px; color: var(--ink-muted); font-size: 12px; text-align: center; }
  .reuse-hint {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex: none;
    gap: 8px;
    padding: 3px 9px 3px 15px;
    font-size: 12px;
    color: var(--ink-secondary);
    border-top: 1px solid var(--border-hairline);
  }
  .reuse-hint kbd { white-space: nowrap; color: var(--ink-primary); }
  .reuse-hint button { padding: 5px; }
  .reuse-hint button:hover { background: var(--bg-hover); color: var(--ink-primary); }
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
    .overlay { --gap: 6px; }
    .quick-find { height: 92dvh; }
    .workspace { grid-template-columns: minmax(0, 1fr); grid-template-rows: minmax(0, 1fr) auto minmax(0, 40%); }
    .workspace > .preview { grid-column: 1; grid-row: 3; }
    .preview { border-left: 0; border-top: 1px solid var(--border-hairline); }
    .searchbar { padding: 7px; gap: 0; flex-wrap: wrap; }
    .query { min-width: 120px; }
    .filterbar { padding: 4px 6px; }
    .swatches { grid-column: 1; grid-row: auto; padding-left: 5px; }
    .quick-find .filter-row button { padding: 5px; }
    .footer button { padding: 5px; }
    .quick-find .footer button.save { display: none; }
  }
  @media (max-width: 490px) {
    .query { flex-basis: calc(100% - 26px); }
    .literal { margin-right: auto; }
    .tool { height: 26px; }
    .filter-row { gap: 0; }
    .filter-row.primary :global(svg) { display: none; }
    .quick-find .footer button.jump { display: none; }
    .footer kbd { display: none; }
    .tiles { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  }
  @media (pointer: coarse) {
    .overlay:not(.floating) { --gap: 6px; }
    .overlay:not(.floating) .quick-find { height: min(646px, 100%); }
    .tool { justify-content: center; min-width: 44px; height: 44px; }
    .tool.close :global(svg) { display: block; }
    .tool.close kbd, .reuse-hint { display: none; }
    .tool.close { margin-left: auto; }
    .filter-row { flex-wrap: nowrap; padding-inline: 0; }
  }
  .compact .searchbar { padding: 2px 6px; }
  .compact .query { max-height: 44px; }
  .compact .filterbar { display: flex; gap: 4px; padding: 0 6px; overflow-x: auto; scrollbar-width: none; }
  .compact .filter-row, .compact .swatches { flex: none; flex-wrap: nowrap; overflow: visible; padding: 0; }
  .compact .filter-row button { height: 36px; }
  .compact .workspace { grid-template-rows: minmax(0, 1fr) auto; }
  .compact .results { min-height: 0; padding-bottom: 0; }
  .compact .results h3 { padding-block: 4px; line-height: 1.2; }
  .compact .result-page { padding-block: 0; min-height: 26px; }
  .compact .pin { max-height: 36%; overflow-y: auto; }
  @media (max-width: 700px) {
    .compact .preview { display: none; }
  }
  .short .workspace { grid-template-columns: minmax(0, 1fr); }
  .short .preview, .short .history, .short .reuse-hint, .short .result-page:not(:has(button)),
  .short .footer:has(.message:empty) { display: none; }
  .short .menu { top: 48px; bottom: auto; }
  .short .footer { min-height: 0; padding-block: 2px; }
  .short .results > .matches:not(.tiles) .result-text { height: auto; }
  .short .results .excerpt { -webkit-line-clamp: 1; line-clamp: 1; }
  .short .results button.result { min-height: 44px; padding-block: 4px; }
</style>
