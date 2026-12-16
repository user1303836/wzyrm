<script lang="ts">
  import { tick } from 'svelte';
  import type { TabDumpHistory, TabGroupMode as GroupMode } from '../lib/navHistory';
  import type { Attachment, Channel, Item, LinkEmbed, TabDumpDetailResponse } from '../lib/types';
  import { channelLabel, channelIndex } from '../lib/channels';
  import { autoExtractTabDump, batchItems, deleteItem, fetchTabDump, modifyItemTags, resolveAssetUrl, savePiece, updateItem } from '../lib/api';
  import { formatDuration } from '../lib/format';
  import { beginChannelMovePointerDrag, type DragPreviewThumb } from '../lib/dragPreview';
  import { detectOpenTabs, isTauri, openUrlsInNewBrowserWindow } from '../lib/native';
  import { normalizeTabUrl, tabSession, tabUrl } from '../lib/tabResume';
  import { openedTabsNotice } from '../lib/tabActions';
  import Icon from './Icon.svelte';
  import TagLabel from './TagLabel.svelte';
  import TagInput from './TagInput.svelte';
  import { autofocus } from '../lib/focus';

  interface TabGroup {
    key: string;
    label: string;
    items: Item[];
  }

  const MEDIA_HOSTS = new Set([
    'youtube.com',
    'youtu.be',
    'soundcloud.com',
    'vimeo.com',
    'bandcamp.com',
    'spotify.com',
    'open.spotify.com',
    'tiktok.com',
    'instagram.com',
    'x.com',
    'twitter.com',
    'twitch.tv',
    'music.apple.com'
  ]);

  let {
    itemId,
    initial = {},
    actionsHeight = $bindable(0),
    channels,
    tauriMac = false,
    refreshNonce = 0,
    onBack,
    onToggleSidebar,
    onOpenMobileSidebar,
    onOpenLightbox,
    onOpenReader,
    onItemContextMenu,
    onAttachmentContextMenu,
    onMoveItemsToChannel,
    onMutated,
    onSaved,
    onToast
  }: {
    itemId: string;
    initial?: TabDumpHistory;
    actionsHeight?: number;
    channels: Channel[];
    tauriMac?: boolean;
    refreshNonce?: number;
    onBack: () => void;
    onToggleSidebar: () => void;
    onOpenMobileSidebar: () => void;
    onOpenLightbox?: (att: Attachment, item: Item) => void;
    onOpenReader: (link: LinkEmbed) => void;
    onItemContextMenu: (e: MouseEvent, item: Item, editTags?: () => void) => void;
    onAttachmentContextMenu: (e: MouseEvent, att: Attachment, item: Item, editTags?: () => void) => void;
    onMoveItemsToChannel?: (itemIds: string[], channelSlug: string) => Promise<void>;
    onMutated: () => void;
    onSaved: (item: Item) => void;
    onToast: (msg: string) => void;
  } = $props();

  let detail = $state.raw<TabDumpDetailResponse | null>(null);
  let loading = $state(true);
  let loadError = $state<string | null>(null);
  let groupBy = $state<GroupMode>('chronological');
  let dumpViewMode = $state<'list' | 'grid'>('list');
  let filterText = $state('');
  let selectedIds = $state<Set<string>>(new Set());
  let lastCheckedId = $state<string | null>(null);

  let autoExtracting = $state(false);
  let openingWindow = $state(false);
  let openTabs = $state.raw<Set<string> | null>(null);
  let detection = 0;
  let changingBatch = $state(false);
  let taggingCount = $state(0);
  const busyBatch = $derived(changingBatch || taggingCount > 0);
  let bulkMoveId = $state('');
  const bulkMoveSlug = $derived(channels.find((ch) => ch.id === bulkMoveId)?.slug ?? '');
  let bulkTagOpen = $state(false);
  let filterInput: HTMLInputElement;
  let viewport: HTMLDivElement;
  let inlineTagInput: TagInput | undefined = $state();

  let addingTagItemId = $state<string | null>(null);
  let inlineTagDraft = $state('');
  let brokenFavicons = $state<Set<string>>(new Set());
  let brokenPreviews = $state<Set<string>>(new Set());
  let expandedGridIds = $state<Set<string>>(new Set());

  const currentChannels = $derived(channelIndex(channels));
  const parent = $derived(detail && currentChannels.item(detail.item));
  const tabs = $derived(detail?.tabs.map(currentChannels.item) ?? []);
  const stats = $derived(
    detail?.stats ?? { total: 0, unfiled: 0, archived: 0, pending: 0, app_tabs: 0, domains: 0 }
  );
  const sourceSlug = $derived(parent?.channel_slug || '_');
  const dumpTitle = $derived(detail?.item.body?.trim() || detail?.thread.title || 'Tab Dump');

  const moveOptions = $derived.by(() => {
    const options = document.createDocumentFragment();
    for (const channel of channels) options.append(new Option(`${channelLabel(channel.slug)}`, channel.slug));
    return options;
  });

  function populateMoves(select: HTMLSelectElement, options: DocumentFragment) {
    const placeholder = select.options[0];
    let rendered: DocumentFragment | undefined;
    function update(next: DocumentFragment) {
      if (rendered?.isEqualNode(next)) return;
      select.replaceChildren(placeholder, next.cloneNode(true));
      rendered = next;
    }
    update(options);
    return { update };
  }

  function tabDomain(it: Item): string {
    const lk = it.links?.[0];
    if (lk?.domain) return lk.domain.toLowerCase();
    try {
      return new URL(tabUrl(it)).hostname.replace(/^www\./, '').toLowerCase();
    } catch {
      return 'other';
    }
  }

  function tabTitle(it: Item): string {
    const lk = it.links?.[0];
    if (lk?.title?.trim()) return lk.title.trim();
    if (typeof it.metadata?.tab_title === 'string' && it.metadata.tab_title.trim()) {
      return it.metadata.tab_title.trim();
    }
    return tabDomain(it) || tabUrl(it);
  }

  function tabPathDisplay(it: Item): string {
    const raw = tabUrl(it);
    try {
      const u = new URL(raw);
      const host = u.hostname.replace(/^www\./, '');
      const path = u.pathname === '/' ? '' : u.pathname;
      return `${host}${path}${u.search ? '…' : ''}`;
    } catch {
      return raw;
    }
  }

  function tabFavicon(it: Item): string | null {
    if (brokenFavicons.has(it.id)) return null;
    const lk = it.links?.[0];
    if (lk?.favicon_url) return resolveAssetUrl(lk.favicon_url);
    if (typeof it.metadata?.favicon_url === 'string' && it.metadata.favicon_url) {
      return it.metadata.favicon_url;
    }
    return null;
  }

  function isAppTab(it: Item): boolean {
    return it.metadata?.tab_kind === 'app';
  }

  function tabSnippet(it: Item): string {
    const lk = it.links?.[0];
    return lk?.description?.trim() || lk?.article_text?.trim() || lk?.article_markdown?.trim() || '';
  }

  function tabFullText(it: Item): string {
    const lk = it.links?.[0];
    return lk?.article_text?.trim() || lk?.article_markdown?.trim() || lk?.description?.trim() || '';
  }

  function toggleGridExpanded(id: string) {
    const next = new Set(expandedGridIds);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    expandedGridIds = next;
  }

  function tabTypeBucket(it: Item): 'Articles' | 'Media' | 'Links' | 'App Tabs' {
    if (isAppTab(it)) return 'App Tabs';
    const dom = tabDomain(it);
    if ((it.attachments?.length ?? 0) > 0 || MEDIA_HOSTS.has(dom)) return 'Media';
    if (it.links?.some((l) => Boolean(l.article_markdown))) return 'Articles';
    return 'Links';
  }

  const filteredTabs = $derived.by(() => {
    const q = filterText.trim().toLowerCase();
    if (!q) return tabs;
    const cleanTag = q.startsWith('#') ? q.slice(1) : q;
    return tabs.filter((it) => {
      if (tabTitle(it).toLowerCase().includes(q)) return true;
      if (tabDomain(it).toLowerCase().includes(q)) return true;
      if (tabUrl(it).toLowerCase().includes(q)) return true;
      if (it.tags?.some((t) => t.name.toLowerCase().includes(cleanTag))) return true;
      if (typeof it.metadata?.tab_group === 'string' && it.metadata.tab_group.toLowerCase().includes(q)) {
        return true;
      }
      return false;
    });
  });

  const groups = $derived.by((): TabGroup[] => {
    const list = filteredTabs;
    if (groupBy === 'chronological') {
      return [{ key: 'all', label: 'All tabs', items: list }];
    }

    if (groupBy === 'site') {
      const map = new Map<string, Item[]>();
      for (const it of list) {
        const d = tabDomain(it);
        const bucket = map.get(d);
        if (bucket) bucket.push(it);
        else map.set(d, [it]);
      }
      return [...map.entries()]
        .sort((a, b) => b[1].length - a[1].length || a[0].localeCompare(b[0]))
        .map(([dom, items]) => ({ key: `site:${dom}`, label: dom, items }));
    }

    if (groupBy === 'tag') {
      const map = new Map<string, Item[]>();
      for (const it of list) {
        const primaryTag = it.tags?.[0]?.name ? `Tag ${it.tags[0].name}` : 'Untagged';
        const bucket = map.get(primaryTag);
        if (bucket) bucket.push(it);
        else map.set(primaryTag, [it]);
      }
      return [...map.entries()]
        .sort((a, b) => {
          if (a[0] === 'Untagged') return 1;
          if (b[0] === 'Untagged') return -1;
          return b[1].length - a[1].length || a[0].localeCompare(b[0]);
        })
        .map(([tag, items]) => ({ key: `tag:${tag}`, label: tag, items }));
    }

    const order: ('Articles' | 'Media' | 'Links' | 'App Tabs')[] = [
      'Articles',
      'Media',
      'Links',
      'App Tabs'
    ];
    const byType = new Map<string, Item[]>(order.map((k) => [k, []]));
    for (const it of list) {
      byType.get(tabTypeBucket(it))!.push(it);
    }
    return order
      .map((label) => ({ key: `type:${label}`, label, items: byType.get(label)! }))
      .filter((g) => g.items.length > 0);
  });

  const visibleOrderIds = $derived(groups.flatMap((g) => g.items.map((it) => it.id)));
  const selectedCount = $derived(selectedIds.size);
  const targetTabs = $derived(selectedCount ? tabs.filter(tab => selectedIds.has(tab.id)) : filteredTabs);
  const session = $derived(tabSession(targetTabs, openTabs));
  const allFilteredSelected = $derived(
    filteredTabs.length > 0 && filteredTabs.every((it) => selectedIds.has(it.id))
  );

  let loadRequestSeq = 0;

  async function loadDump(silent = false) {
    const reqSeq = ++loadRequestSeq;
    const restoreTop = !detail && initial.tabDumpView?.scrollTop;
    if (!silent) {
      loading = true;
      loadError = null;
    }
    try {
      const res = await fetchTabDump(itemId);
      if (reqSeq !== loadRequestSeq) return;
      detail = res;
      loadError = null;
      const validIds = new Set(res.tabs.map((t) => t.id));
      let pruned = false;
      const nextSel = new Set<string>();
      for (const id of selectedIds) {
        if (validIds.has(id)) nextSel.add(id);
        else pruned = true;
      }
      if (pruned) selectedIds = nextSel;
    } catch (err) {
      if (reqSeq !== loadRequestSeq) return;
      if (!silent || !detail) {
        loadError = err instanceof Error ? err.message : 'Failed to load tab dump';
      }
    } finally {
      if (reqSeq === loadRequestSeq) {
        loading = false;
        if (restoreTop) {
          await tick();
          if (reqSeq === loadRequestSeq && viewport) viewport.scrollTop = restoreTop;
        }
      }
    }
  }

  let loadedForId = '';
  let lastNonce = -1;
  $effect(() => {
    const curId = itemId;
    const curNonce = refreshNonce;
    if (curId !== loadedForId) {
      loadedForId = curId;
      lastNonce = curNonce;
      detail = null;
      loading = true;
      loadError = null;
      selectedIds = new Set(initial.selectedTabIds);
      lastCheckedId = null;
      filterText = initial.tabDumpView?.filterText ?? '';
      groupBy = initial.tabDumpView?.groupBy ?? 'chronological';
      dumpViewMode = initial.tabDumpView?.mode ?? 'list';
      bulkMoveId = initial.tabDumpView?.destinationId ?? '';
      bulkTagOpen = false;
      addingTagItemId = null;
      loadDump(false);
    } else if (curNonce !== lastNonce) {
      lastNonce = curNonce;
      loadDump(true);
    }
  });

  $effect(() => {
    if (!bulkMoveId && channels.length > 0) {
      const alt = channels.find((c) => c.slug !== sourceSlug && c.kind !== 'scratchpad') ?? channels[0];
      bulkMoveId = alt.id;
    }
  });

  $effect(() => {
    if (!selectedCount) {
      bulkTagOpen = false;
      actionsHeight = 0;
    }
  });

  export function snapshot(id: string): TabDumpHistory | undefined {
    if (id !== loadedForId || !detail) return;
    return {
      selectedTabIds: [...selectedIds],
      tabDumpView: { filterText, groupBy, mode: dumpViewMode, destinationId: bulkMoveId, scrollTop: viewport.scrollTop }
    };
  }

  export function clearSelection(): boolean {
    if (selectedIds.size === 0) return false;
    selectedIds = new Set();
    lastCheckedId = null;
    bulkTagOpen = false;
    return true;
  }

  function toggleRow(id: string, shiftKey = false) {
    const next = new Set(selectedIds);
    if (shiftKey && lastCheckedId) {
      const a = visibleOrderIds.indexOf(lastCheckedId);
      const b = visibleOrderIds.indexOf(id);
      if (a >= 0 && b >= 0) {
        const [lo, hi] = a < b ? [a, b] : [b, a];
        for (let i = lo; i <= hi; i++) next.add(visibleOrderIds[i]);
        selectedIds = next;
        lastCheckedId = id;
        return;
      }
    }
    if (next.has(id)) next.delete(id);
    else next.add(id);
    selectedIds = next;
    lastCheckedId = id;
  }

  function toggleAllFiltered() {
    if (allFilteredSelected) {
      const next = new Set(selectedIds);
      for (const tab of filteredTabs) next.delete(tab.id);
      selectedIds = next;
      lastCheckedId = null;
    } else {
      selectedIds = new Set([...selectedIds, ...filteredTabs.map((t) => t.id)]);
    }
  }

  function toggleGroup(groupItems: Item[]) {
    const allIn = groupItems.every((it) => selectedIds.has(it.id));
    const next = new Set(selectedIds);
    for (const it of groupItems) {
      if (allIn) next.delete(it.id);
      else next.add(it.id);
    }
    selectedIds = next;
  }

  function handleTabPointerDown(e: PointerEvent, it: Item) {
    const draggingSelected = selectedIds.has(it.id) && selectedIds.size > 1;
    const dragItems = draggingSelected ? tabs.filter((t) => selectedIds.has(t.id)) : [it];
    const ids = dragItems.map((t) => t.id);

    const thumbs: DragPreviewThumb[] = dragItems
      .slice(0, 3)
      .map((t) => {
        const visual = t.attachments?.find((a) => a.kind === 'image' || a.thumb_url);
        const imgUrl = visual
          ? resolveAssetUrl(visual.thumb_url || visual.content_url)
          : t.links?.[0]?.image_url
            ? resolveAssetUrl(t.links[0].image_url)
            : null;
        return { url: imgUrl, icon: 'link' as const, isVideo: visual?.kind === 'video' };
      })
      .filter((x) => Boolean(x.url));

    beginChannelMovePointerDrag(e, {
      itemIds: ids,
      sourceChannelSlug: null,
      preview: {
        kind: ids.length > 1 ? 'group' : 'tab',
        title: ids.length > 1 ? `${ids.length} tabs` : tabTitle(it),
        subtitle: ids.length > 1 ? 'Drop on a channel to extract' : `${tabDomain(it)} · Drop on a channel`,
        thumbUrl: thumbs[0]?.url ?? null,
        thumbs,
        icon: ids.length > 1 ? 'layers' : 'link',
        count: ids.length
      },
      onDropChannel: async (droppedIds, targetSlug) => {
        if (onMoveItemsToChannel) {
          await onMoveItemsToChannel(droppedIds, targetSlug);
        } else {
          await batchItems({
            item_ids: droppedIds,
            action: 'move',
            channel_slug: targetSlug,
            clear_thread: true
          });
          onToast(`Moved ${droppedIds.length} ${droppedIds.length === 1 ? 'tab' : 'tabs'} to ${channelLabel(targetSlug)}`);
          await loadDump(true);
          onMutated();
        }
      }
    });
  }

  async function handleAutoExtract() {
    if (autoExtracting) return;
    autoExtracting = true;
    try {
      const res = await autoExtractTabDump(itemId);
      await loadDump(true);
      onMutated();
      if (res.moved > 0) {
        onToast(`Auto-extracted ${res.moved} ${res.moved === 1 ? 'tab' : 'tabs'} · ${res.remaining} remaining`);
      } else {
        onToast('No tabs matched active routing rules or channel tags');
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Auto-extract failed');
    } finally {
      autoExtracting = false;
    }
  }

  async function refreshOpenTabs() {
    const request = ++detection;
    const keys = await detectOpenTabs();
    if (request !== detection) return null;
    openTabs = keys;
    return keys;
  }

  $effect(() => {
    if (!itemId || !isTauri()) return;
    openTabs = null;
    void refreshOpenTabs();
    const refresh = () => { if (!openingWindow) void refreshOpenTabs(); };
    window.addEventListener('focus', refresh);
    return () => {
      detection++;
      window.removeEventListener('focus', refresh);
    };
  });

  async function handleOpenInWindow(source = targetTabs, missingOnly = false) {
    if (openingWindow) return;
    openingWindow = true;
    const id = itemId;
    try {
      const keys = missingOnly ? await refreshOpenTabs() : openTabs;
      if (id !== itemId) return;
      if (missingOnly && !keys) return onToast('Could not check open tabs. Use Open all to continue.');
      const current = tabSession(source, keys);
      const urls = missingOnly ? current.missing : current.urls;
      if (!urls.length) return onToast(missingOnly ? 'All tabs are already open' : 'No remaining tabs to open');
      const opened = await openUrlsInNewBrowserWindow(urls);
      if (id !== itemId) return;
      if (keys && opened === urls.length) openTabs = new Set([...keys, ...urls.map(normalizeTabUrl)]);
      else if (isTauri()) void refreshOpenTabs();
      onToast(openedTabsNotice(opened, urls.length));
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed to open tabs');
    } finally {
      openingWindow = false;
    }
  }

  async function extractIdsToChannel(ids: string[], targetSlug: string) {
    if (!targetSlug || ids.length === 0 || busyBatch) return;
    changingBatch = true;
    try {
      const res = await batchItems({
        item_ids: ids,
        action: 'move',
        channel_slug: targetSlug,
        clear_thread: true
      });
      const movedSet = new Set(ids);
      const nextSel = new Set([...selectedIds].filter((id) => !movedSet.has(id)));
      selectedIds = nextSel;
      await loadDump(true);
      onMutated();
      onToast(`Extracted ${res.affected} ${res.affected === 1 ? 'tab' : 'tabs'} to ${channelLabel(targetSlug)}`);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Extract failed');
    } finally {
      changingBatch = false;
    }
  }

  async function saveCollection() {
    if (!selectedCount || busyBatch || !bulkMoveSlug) return;
    const tab_ids = tabs.filter((tab) => selectedIds.has(tab.id)).map((tab) => tab.id);
    changingBatch = true;
    try {
      const post = await savePiece(bulkMoveId, { derived_kind: 'tab_collection', source_item_id: itemId, tab_ids });
      clearSelection();
      onSaved(post);
      onMutated();
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Could not save collection.');
    } finally {
      changingBatch = false;
    }
  }

  async function tagSelection(tags: string[]) {
    if (!selectedIds.size) return;
    taggingCount++;
    try {
      const res = await batchItems({
        item_ids: [...selectedIds],
        action: 'tag',
        add_tags: tags
      });
      await loadDump(true);
      onMutated();
      onToast(`Tagged ${res.affected} ${res.affected === 1 ? 'tab' : 'tabs'}`);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Batch tag failed');
    } finally {
      taggingCount--;
    }
  }

  async function handleBulkDelete() {
    if (selectedIds.size === 0 || busyBatch) return;
    changingBatch = true;
    try {
      const res = await batchItems({
        item_ids: [...selectedIds],
        action: 'delete'
      });
      selectedIds = new Set();
      await loadDump(true);
      onMutated();
      onToast(`Deleted ${res.affected} ${res.affected === 1 ? 'tab' : 'tabs'}`);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Batch delete failed');
    } finally {
      changingBatch = false;
    }
  }

  async function handleMoveSingle(it: Item, targetSlug: string) {
    if (!targetSlug) return;
    try {
      await updateItem(it.id, { channel_slug: targetSlug, clear_thread: true });
      const next = new Set(selectedIds);
      next.delete(it.id);
      selectedIds = next;
      await loadDump(true);
      onMutated();
      onToast(`Moved to ${channelLabel(targetSlug)}`);
    } catch {
      onToast('Move failed');
    }
  }

  async function handleDeleteSingle(it: Item) {
    try {
      await deleteItem(it.id);
      const next = new Set(selectedIds);
      next.delete(it.id);
      selectedIds = next;
      await loadDump(true);
      onMutated();
    } catch {
      onToast('Delete failed');
    }
  }

  function openTags(tab: Item) {
    if (addingTagItemId === tab.id) return inlineTagInput?.focus();
    addingTagItemId = tab.id;
    inlineTagDraft = '';
  }

  async function handleAddSingleTag(it: Item, tags: string[]) {
    try {
      await modifyItemTags(it.id, tags);
      await loadDump(true);
      onMutated();
    } catch {
      onToast('Failed to add tag');
    }
  }

  async function handleRemoveSingleTag(it: Item, tagName: string) {
    try {
      await modifyItemTags(it.id, [], [tagName]);
      await loadDump(true);
      onMutated();
    } catch {}
  }

  const groupOptions: { id: GroupMode; label: string }[] = [
    { id: 'chronological', label: 'Chronological' },
    { id: 'site', label: 'By Site' },
    { id: 'tag', label: 'By Tag' },
    { id: 'type', label: 'By Type' }
  ];
</script>

{#snippet openIndicator(url: string)}
  {#if openTabs?.has(normalizeTabUrl(url))}
    <span data-tab-open class="inline-flex items-center gap-1 text-[11px] text-[var(--ink-secondary)] shrink-0" title="Already open in a browser window">
      <Icon name="browser-tabs" size={12} /> Open
    </span>
  {/if}
{/snippet}

<div class="dump flex-1 min-w-0 min-h-0 flex flex-col bg-[var(--bg-canvas)] relative">
  <!-- Full-canvas header matching App.svelte height + macOS traffic-light clearance -->
  <header
    data-wzyrm-part="header"
    data-tauri-drag-region={tauriMac ? '' : undefined}
    class="workspace-header main-header"
  >
    <div class="dump-path flex items-center gap-1.5 min-w-0 overflow-hidden">
      <button
        type="button"
        onclick={onOpenMobileSidebar}
        class="md:hidden p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer shrink-0"
        aria-label="Open channels"
      >
        <Icon name="menu" size={16} />
      </button>

      <button
        type="button"
        onclick={onToggleSidebar}
        class="hidden md:inline-flex p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer shrink-0"
        title="Toggle sidebar"
        aria-label="Toggle sidebar"
      >
        <Icon name="sidebar" size={16} />
      </button>

      <button
        type="button"
        onclick={onBack}
        class="h-7 px-2 rounded-md text-[12px] font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] inline-flex items-center gap-1 transition cursor-pointer shrink-0"
        aria-label={`Back to ${channelLabel(sourceSlug)}`}
        title={`Back to ${channelLabel(sourceSlug)}`}
      >
        <Icon name="arrow-left" size={13} />
        <span class="font-mono-meta hidden @[660px]/toolbar:inline">{channelLabel(sourceSlug)}</span>
      </button>

      <span class="hidden @[660px]/toolbar:inline text-[var(--border-strong)] shrink-0">/</span>

      <h1 oncontextmenu={(e) => parent && onItemContextMenu(e, parent)} class="text-[14px] font-semibold tracking-[-0.015em] text-[var(--ink-primary)] truncate">
        {dumpTitle}
      </h1>

      <span class="font-mono-meta text-[11px] text-[var(--ink-muted)] hidden sm:inline shrink-0 tabular-nums">
        {tabs.length}{stats.total > tabs.length ? `/${stats.total}` : ''}
      </span>

      {#if stats.pending > 0}
        <span class="hidden @[810px]/toolbar:inline-flex items-center gap-1 font-mono-meta text-[10.5px] text-[var(--ink-muted)] shrink-0">
          <svg class="w-3 h-3 wzyrm-spin" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.2" stroke-width="1.5" />
            <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
          </svg>
          <span>Archiving {stats.pending}…</span>
        </span>
      {/if}
    </div>

    <div class="dump-actions flex items-center gap-1.5 shrink-0">
      <button
        type="button"
        disabled={autoExtracting || tabs.length === 0}
        onclick={handleAutoExtract}
        class="h-7 px-2.5 rounded-md bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] border border-[var(--border-subtle)] text-[11.5px] font-medium text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition cursor-pointer disabled:opacity-40"
        aria-label="Apply filing rules"
        title="Apply filing rules"
      >
        <Icon name="sliders" size={12} />
        <span class="hidden @[735px]/toolbar:inline">{autoExtracting ? 'Extracting…' : 'Auto-Extract (Rules)'}</span>
        <span class="hidden @[340px]/toolbar:inline @[735px]/toolbar:hidden">Rules</span>
      </button>

      {#if openTabs && session.urls.length}
        <button type="button" disabled={openingWindow || !session.missing.length}
          onclick={() => handleOpenInWindow(targetTabs, true)}
          title="Reopen only tabs missing from your browser windows"
          class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:bg-[var(--bg-hover)] text-[11.5px] font-medium text-[var(--ink-primary)] inline-flex items-center gap-1.5 cursor-pointer disabled:text-[var(--ink-muted)] disabled:cursor-default">
          <Icon name="browser-tabs" size={13} />
          <span>Reopen missing ({session.missing.length})</span>
        </button>
      {/if}
      <button
        type="button"
        disabled={openingWindow || !session.urls.length}
        onclick={() => handleOpenInWindow()}
        class="h-7 px-2.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium inline-flex items-center gap-1.5 transition cursor-pointer disabled:opacity-40"
        title={selectedCount > 0 ? `Open ${selectedCount} selected tabs in a new browser window` : 'Open all remaining tabs in a new browser window'}
      >
        <Icon name="external-link" size={12} />
        <span>{selectedCount > 0 ? `Open ${selectedCount}` : 'Open all'}</span>
      </button>
    </div>
  </header>

  <!-- Sub-toolbar: Group By pills + instant filter + select all -->
  <div class="px-3 sm:px-6 py-2 border-b border-[var(--border-hairline)] bg-[var(--bg-canvas)] flex items-center justify-between gap-2 flex-wrap shrink-0">
    <div class="flex items-center gap-2 flex-wrap">
      <div class="flex items-center bg-[var(--bg-subtle)] p-0.5 rounded-md border border-[var(--border-hairline)]">
        {#each groupOptions as opt (opt.id)}
          <button
            type="button"
            onclick={() => (groupBy = opt.id)}
            class={`h-6 px-2.5 rounded-sm text-[11.5px] transition cursor-pointer ${
              groupBy === opt.id
                ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] font-medium'
                : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
            }`}
          >
            {opt.label}
          </button>
        {/each}
      </div>

      {#if openTabs && session.urls.length}
        <span class="text-[11.5px] text-[var(--ink-secondary)] tabular-nums" role="status">
          {session.missing.length} missing · {session.alreadyOpen} already open
        </span>
      {:else}
        <span class="hidden lg:inline font-mono-meta text-[11px] text-[var(--ink-muted)] tabular-nums">
          {stats.domains} {stats.domains === 1 ? 'site' : 'sites'}
          {#if stats.app_tabs > 0}
            · {stats.app_tabs} app {stats.app_tabs === 1 ? 'tab' : 'tabs'}
          {/if}
        </span>
      {/if}
    </div>

    <div class="flex items-center gap-2 min-w-0">
      <div class="relative flex items-center">
        <Icon name="search" size={12} class="absolute left-2 text-[var(--ink-muted)] pointer-events-none" />
        <input
          bind:this={filterInput}
          use:autofocus
          bind:value={filterText}
          onkeydown={(e) => {
            if (e.key === 'Escape' && !e.isComposing && filterText) {
              e.preventDefault();
              e.stopPropagation();
              filterText = '';
            }
          }}
          placeholder="Filter tabs…"
          aria-label="Filter tabs"
          class="h-7 w-40 sm:w-52 pl-7 pr-6 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] focus:border-[var(--accent-border)] text-[11.5px] text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none"
        />
        {#if filterText}
          <button
            type="button"
            onclick={() => { filterText = ''; filterInput.focus(); }}
            class="absolute right-1.5 text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
            aria-label="Clear filter"
          >
            <Icon name="x" size={11} />
          </button>
        {/if}
      </div>

      {#if filteredTabs.length > 0}
        <button
          type="button"
          onclick={toggleAllFiltered}
          class="h-7 px-2 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer whitespace-nowrap"
        >
          {allFilteredSelected ? 'Deselect all' : 'Select all'}
        </button>
      {/if}

      <div class="flex items-center bg-[var(--bg-subtle)] p-0.5 rounded-md border border-[var(--border-hairline)] shrink-0">
        <button
          type="button"
          onclick={() => (dumpViewMode = 'list')}
          class={`h-6 px-2 rounded-sm text-[11.5px] inline-flex items-center gap-1 transition cursor-pointer ${
            dumpViewMode === 'list'
              ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] font-medium'
              : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
          }`}
          title="Compact list view"
        >
          <Icon name="list" size={12} />
          <span class="hidden sm:inline">List</span>
        </button>
        <button
          type="button"
          onclick={() => (dumpViewMode = 'grid')}
          class={`h-6 px-2 rounded-sm text-[11.5px] inline-flex items-center gap-1 transition cursor-pointer ${
            dumpViewMode === 'grid'
              ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] font-medium'
              : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
          }`}
          title="Visual grid view"
        >
          <Icon name="grid" size={12} />
          <span class="hidden sm:inline">Grid</span>
        </button>
      </div>
    </div>
  </div>

  <!-- Main scrollable tab triage workspace -->
  <div bind:this={viewport} class="flex-1 overflow-y-auto px-3 sm:px-6 py-4"
    style:padding-bottom={actionsHeight ? `${actionsHeight + 24}px` : undefined}
    style:scroll-padding-bottom={actionsHeight ? `${actionsHeight + 20}px` : undefined}>
    <div class={`${dumpViewMode === 'grid' ? 'max-w-5xl' : 'max-w-4xl'} mx-auto pb-16 space-y-5`}>
      {#if loading && !detail}
        <div class="py-16 flex items-center justify-center gap-2 text-xs text-[var(--ink-muted)] wzyrm-loading-delayed">
          <svg class="w-3 h-3 wzyrm-spin shrink-0" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.2" stroke-width="1.5" />
            <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
          </svg>
          <span class="font-mono-meta text-[11.5px]">Loading tab dump…</span>
        </div>
      {:else if loadError && !detail}
        <div class="py-16 flex flex-col items-center justify-center text-center">
          <div class="w-9 h-9 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-muted)] mb-2.5">
            <Icon name="alert-circle" size={16} />
          </div>
          <div class="text-[13.5px] font-medium text-[var(--ink-primary)]">Couldn't load tab dump</div>
          <p class="font-mono-meta text-[11px] text-[var(--ink-muted)] mt-1">{loadError}</p>
          <button
            type="button"
            onclick={() => loadDump(false)}
            class="mt-3 h-7 px-3 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] transition cursor-pointer"
          >
            Retry
          </button>
        </div>
      {:else if !loading && !loadError && detail && tabs.length === 0}
        <div class="py-16 text-center space-y-2">
          <div class="w-10 h-10 mx-auto rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--status-ok)]">
            <Icon name="check-circle" size={18} />
          </div>
          <div class="text-[14px] font-semibold text-[var(--ink-primary)]">All tabs triaged</div>
          <div class="pt-2">
            <button
              type="button"
              onclick={onBack}
              class="h-7 px-3 rounded-md bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] text-xs font-medium text-[var(--ink-primary)] cursor-pointer"
            >
              Back to {channelLabel(sourceSlug)}
            </button>
          </div>
        </div>
      {:else if filteredTabs.length === 0}
        <div class="py-14 text-center text-xs text-[var(--ink-muted)]">
          No tabs match "{filterText}".
        </div>
      {:else}
        {#each groups as grp (grp.key)}
          {@const grpAllSelected = grp.items.length > 0 && grp.items.every((it) => selectedIds.has(it.id))}
          {@const grpSomeSelected = grp.items.some((it) => selectedIds.has(it.id))}
          <section class="space-y-1.5">
            {#if groupBy !== 'chronological'}
              <div class="flex items-center justify-between gap-2 pb-1 border-b border-[var(--border-hairline)]">
                <div class="flex items-center gap-2 min-w-0">
                  <button
                    type="button"
                    onclick={() => toggleGroup(grp.items)}
                    class={`w-4 h-4 rounded-[4px] border flex items-center justify-center transition cursor-pointer shrink-0 ${
                      grpAllSelected
                        ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)]'
                        : grpSomeSelected
                          ? 'bg-[var(--accent-soft)] border-[var(--accent)] text-[var(--accent)]'
                          : 'border-[var(--border-strong)] bg-[var(--bg-canvas)] text-transparent hover:border-[var(--ink-secondary)]'
                    }`}
                    aria-label={`Select all in ${grp.label}`}
                  >
                    <Icon name="check" size={10} strokeWidth={2.4} />
                  </button>
                  <span class="text-[12px] font-semibold text-[var(--ink-primary)] truncate">{grp.label}</span>
                  <span class="font-mono-meta text-[11px] text-[var(--ink-muted)] tabular-nums">{grp.items.length}</span>
                </div>

                <div class="flex items-center gap-1.5 shrink-0">
                  <button
                    type="button"
                    onclick={() => handleOpenInWindow(grp.items)}
                    class="px-2 py-0.5 rounded-sm text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
                    title={`Open ${grp.items.length} tabs from ${grp.label}`}
                  >
                    Open
                  </button>
                  <select
                    aria-label={`Extract ${grp.label} to channel`}
                    onchange={(e) => {
                      const slug = e.currentTarget.value;
                      e.currentTarget.value = '';
                      if (slug) extractIdsToChannel(grp.items.map((x) => x.id), slug);
                    }}
                    class="h-6 max-w-40 px-1.5 rounded-sm bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] border border-[var(--border-hairline)] text-[11px] font-mono-meta text-[var(--ink-secondary)] outline-none cursor-pointer"
                  >
                    <option value="">Extract group →</option>
                    {#each channels as ch (ch.id)}
                      <option value={ch.slug}>{channelLabel(ch.slug)}</option>
                    {/each}
                  </select>
                </div>
              </div>
            {/if}

            {#if dumpViewMode === 'grid'}
              <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-2.5" data-tab-dump-grid>
                {#each grp.items as tab (tab.id)}
                  {@const isSel = selectedIds.has(tab.id)}
                  {@const appTab = isAppTab(tab)}
                  {@const url = tabUrl(tab)}
                  {@const title = tabTitle(tab)}
                  {@const fav = tabFavicon(tab)}
                  {@const lk = tab.links?.[0]}
                  {@const visualAtt = tab.attachments?.find((a) => a.kind === 'image' || a.kind === 'video') ?? null}
                  {@const hasOgThumb = !visualAtt && !appTab && Boolean(lk?.image_url) && !brokenPreviews.has(tab.id)}
                  {@const snippet = tabSnippet(tab)}
                  {@const fullSaved = tabFullText(tab)}
                  {@const isExpanded = expandedGridIds.has(tab.id)}
                  {@const pinnedTab = tab.metadata?.pinned === true}
                  {@const tabGroupName = typeof tab.metadata?.tab_group === 'string' ? tab.metadata.tab_group : ''}
                  <article
                    oncontextmenu={(e) => onItemContextMenu(e, tab, () => openTags(tab))}
                    data-tab-grid-card={tab.id}
                    class={`group relative rounded-lg border overflow-hidden flex flex-col transition ${
                      isSel
                        ? 'border-[var(--accent)] ring-1 ring-[var(--accent)] bg-[var(--accent-soft)]/30'
                        : appTab
                          ? 'border-[var(--border-subtle)] bg-[var(--bg-subtle)]/45 hover:border-[var(--border-strong)]'
                          : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:border-[var(--border-strong)]'
                    }`}
                  >
                    {#if visualAtt}
                      <div class="relative aspect-[16/9] bg-[var(--bg-subtle)] overflow-hidden border-b border-[var(--border-hairline)] shrink-0">
                        <button
                          type="button"
                          oncontextmenu={(e) => onAttachmentContextMenu(e, visualAtt, tab, () => openTags(tab))}
                          onclick={() => onOpenLightbox?.(visualAtt, tab)}
                          class="w-full h-full block cursor-zoom-in relative"
                          aria-label={`Preview ${visualAtt.filename}`}
                        >
                          {#if visualAtt.kind === 'image'}
                            <img
                              src={resolveAssetUrl(visualAtt.thumb_url || visualAtt.content_url)}
                              alt={visualAtt.filename}
                              loading="lazy"
                              draggable="false"
                              class="w-full h-full object-cover"
                            />
                          {:else if visualAtt.thumb_url}
                            <img
                              src={resolveAssetUrl(visualAtt.thumb_url)}
                              alt={visualAtt.filename}
                              loading="lazy"
                              draggable="false"
                              class="w-full h-full object-cover"
                            />
                          {:else}
                            <div class="w-full h-full flex items-center justify-center text-[var(--ink-muted)]">
                              <Icon name="video" size={22} />
                            </div>
                          {/if}
                          {#if visualAtt.kind === 'video'}
                            <span class="pointer-events-none absolute bottom-1.5 right-1.5 font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm bg-black/70 text-white inline-flex items-center gap-1">
                              <Icon name="play" size={9} />
                              {#if visualAtt.duration_ms}<span>{formatDuration(visualAtt.duration_ms)}</span>{/if}
                            </span>
                          {/if}
                        </button>
                      </div>
                    {:else if hasOgThumb && lk?.image_url}
                      <a
                        href={url}
                        target="_blank"
                        rel="noopener noreferrer"
                        class="relative aspect-[16/9] bg-[var(--bg-subtle)] overflow-hidden border-b border-[var(--border-hairline)] block shrink-0"
                      >
                        <img
                          src={resolveAssetUrl(lk.image_url)}
                          alt={title}
                          loading="lazy"
                          draggable="false"
                          onerror={() => {
                            brokenPreviews = new Set([...brokenPreviews, tab.id]);
                          }}
                          class="w-full h-full object-cover object-center"
                        />
                      </a>
                    {/if}

                    <div class="p-3 flex-1 flex flex-col gap-2 min-w-0">
                      <div class="flex items-center justify-between gap-2 min-w-0">
                        <div class="flex items-center gap-1.5 min-w-0">
                          <button
                            type="button"
                            onclick={(e) => toggleRow(tab.id, e.shiftKey)}
                            class={`w-4 h-4 rounded-[4px] border flex items-center justify-center transition cursor-pointer shrink-0 ${
                              isSel
                                ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)]'
                                : 'border-[var(--border-strong)] bg-[var(--bg-canvas)] text-transparent hover:border-[var(--ink-secondary)]'
                            }`}
                            aria-label={isSel ? `Deselect ${title}` : `Select ${title}`}
                          >
                            <Icon name="check" size={10} strokeWidth={2.4} />
                          </button>

                          <button
                            type="button"
                            onpointerdown={(e) => handleTabPointerDown(e, tab)}
                            onclick={(e) => e.stopPropagation()}
                            class="p-0.5 rounded-sm text-[var(--ink-faint)] group-hover:text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-grab active:cursor-grabbing touch-none shrink-0"
                            title="Drag onto a sidebar channel to extract"
                            aria-label={`Drag ${title} to a channel`}
                          >
                            <Icon name="grip" size={12} />
                          </button>

                          <div class="w-4 h-4 flex items-center justify-center shrink-0">
                            {#if fav}
                              <img
                                src={fav}
                                alt=""
                                onerror={() => {
                                  brokenFavicons = new Set([...brokenFavicons, tab.id]);
                                }}
                                class="favicon w-4 h-4"
                              />
                            {:else}
                              <Icon name="globe" size={12} class="text-[var(--ink-muted)]" />
                            {/if}
                          </div>

                          <a
                            href={url}
                            target="_blank"
                            rel="noopener noreferrer"
                            class="font-mono-meta text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] truncate"
                          >
                            {tabDomain(tab)}
                          </a>
                        </div>

                        <div class="flex items-center gap-1 shrink-0">
                          {@render openIndicator(url)}
                          {#if appTab}
                            <span class="font-mono-meta text-[10px] px-1.5 py-0.2 rounded-sm bg-[var(--bg-canvas)] border border-[var(--border-hairline)] text-[var(--ink-muted)]">
                              App tab
                            </span>
                          {/if}
                          {#if pinnedTab}
                            <Icon name="pin" size={11} class="text-[var(--ink-muted)]" />
                          {/if}
                          <a
                            href={url}
                            target="_blank"
                            rel="noopener noreferrer"
                            class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition"
                            title="Open in browser"
                            aria-label={`Open ${title} in browser`}
                          >
                            <Icon name="external-link" size={11} />
                          </a>
                        </div>
                      </div>

                      <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
                      <div
                        onclick={(e) => {
                          if ((e.target as Element | null)?.closest('a, button')) return;
                          if (lk?.article_markdown) {
                            onOpenReader(lk);
                          } else if (fullSaved) {
                            toggleGridExpanded(tab.id);
                          }
                        }}
                        class={`min-w-0 space-y-1 flex-1 ${
                          lk?.article_markdown || fullSaved ? 'cursor-pointer' : ''
                        }`}
                      >
                        <div
                          class={`text-[13px] leading-snug line-clamp-2 ${
                            appTab
                              ? 'text-[var(--ink-secondary)] font-normal'
                              : 'text-[var(--ink-primary)] font-medium'
                          }`}
                        >
                          {#if !lk?.article_markdown && !fullSaved}
                            <a
                              href={url}
                              target="_blank"
                              rel="noopener noreferrer"
                              class="hover:underline underline-offset-2"
                            >
                              {title}
                            </a>
                          {:else}
                            {title}
                          {/if}
                        </div>

                        {#if !appTab && snippet}
                          <div
                            class={`text-[11.5px] leading-[1.5] text-[var(--ink-secondary)] break-words ${
                              isExpanded ? 'whitespace-pre-wrap' : 'line-clamp-3'
                            }`}
                          >
                            {isExpanded ? fullSaved : snippet}
                          </div>
                        {:else}
                          <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">
                            {tabPathDisplay(tab)}
                          </div>
                        {/if}
                      </div>

                      {#if tabGroupName || (tab.tags && tab.tags.length > 0) || addingTagItemId === tab.id}
                        <div class="flex items-center flex-wrap gap-1">
                          {#if tabGroupName}
                            <span class="font-mono-meta text-[10px] px-1.5 py-0.2 rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-muted)]">
                              {tabGroupName}
                            </span>
                          {/if}
                          {#each tab.tags ?? [] as tg (tg.id)}
                            {@const isAuto = tg.source === 'auto'}
                            <span
                              class={`inline-flex items-center gap-1 font-mono-meta text-[10px] px-1.5 py-0.2 rounded-sm ${
                                isAuto
                                  ? 'border border-dashed border-[var(--border-subtle)] text-[var(--ink-secondary)]'
                                  : 'bg-[var(--bg-subtle)] text-[var(--ink-secondary)]'
                              }`}
                            >
                              <TagLabel name={tg.name} />
                              <button
                                type="button"
                                onclick={() => handleRemoveSingleTag(tab, tg.name)}
                                class="text-[var(--ink-muted)] hover:text-[var(--status-danger)] cursor-pointer"
                                aria-label={`Remove tag ${tg.name}`}
                              >
                                <Icon name="x" size={9} />
                              </button>
                            </span>
                          {/each}
                          {#if addingTagItemId === tab.id}
                            <TagInput variant="tab" bind:this={inlineTagInput} bind:draft={inlineTagDraft}
                              onAdd={(tags) => handleAddSingleTag(tab, tags)} onClose={() => addingTagItemId = null} />
                          {/if}
                        </div>
                      {/if}

                      <div class="pt-2 mt-auto border-t border-[var(--border-hairline)] flex items-center justify-between gap-1.5">
                        <div class="flex items-center gap-1">
                          {#if lk?.article_markdown}
                            <button
                              type="button"
                              onclick={() => onOpenReader(lk)}
                              class="h-6 px-2 rounded-sm bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] border border-[var(--border-hairline)] text-[11px] font-medium text-[var(--ink-primary)] inline-flex items-center gap-1 transition cursor-pointer"
                            >
                              <Icon name="book-open" size={11} />
                              <span>Read</span>
                            </button>
                          {:else if lk?.status === 'pending'}
                            <span class="font-mono-meta text-[10px] text-[var(--ink-faint)]">archiving…</span>
                          {/if}
                        </div>

                        <div class="flex items-center gap-0.5">
                          <select
                            use:populateMoves={moveOptions}
                            aria-label={`Move ${title} to channel`}
                            onchange={(e) => {
                              const slug = e.currentTarget.value;
                              e.currentTarget.value = '';
                              if (slug) handleMoveSingle(tab, slug);
                            }}
                            class="h-6 px-1.5 rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] font-mono-meta text-[10.5px] text-[var(--ink-secondary)] outline-none cursor-pointer max-w-[96px]"
                          >
                            <option value="">Move →</option>
                          </select>
                          <button
                            type="button"
                            onclick={() => openTags(tab)}
                            class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer"
                            title="Add tag"
                            aria-label="Add tag"
                          >
                            <Icon name="tag" size={12} />
                          </button>
                          <button
                            type="button"
                            onclick={() => handleDeleteSingle(tab)}
                            class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--status-danger)] hover:bg-[var(--status-danger-soft)] cursor-pointer"
                            title="Delete tab"
                            aria-label={`Delete ${title}`}
                          >
                            <Icon name="trash" size={12} />
                          </button>
                        </div>
                      </div>
                    </div>
                  </article>
                {/each}
              </div>
            {:else}
            <div class="divide-y divide-[var(--border-hairline)] rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-canvas)] overflow-hidden">
              {#each grp.items as tab (tab.id)}
                {@const isSel = selectedIds.has(tab.id)}
                {@const appTab = isAppTab(tab)}
                {@const url = tabUrl(tab)}
                {@const title = tabTitle(tab)}
                {@const fav = tabFavicon(tab)}
                {@const lk = tab.links?.[0]}
                {@const pinnedTab = tab.metadata?.pinned === true}
                {@const tabGroupName = typeof tab.metadata?.tab_group === 'string' ? tab.metadata.tab_group : ''}
                <article
                  oncontextmenu={(e) => onItemContextMenu(e, tab, () => openTags(tab))}
                  data-tab-list-row={tab.id}
                  class={`group flex items-start gap-2.5 px-3 py-2 transition ${
                    isSel
                      ? 'bg-[var(--accent-soft)]/50'
                      : appTab
                        ? 'bg-[var(--bg-subtle)]/35 hover:bg-[var(--bg-hover)]/45'
                        : 'hover:bg-[var(--bg-hover)]/40'
                  }`}
                >
                  <button
                    type="button"
                    onclick={(e) => toggleRow(tab.id, e.shiftKey)}
                    class={`mt-1 w-4 h-4 rounded-[4px] border flex items-center justify-center transition cursor-pointer shrink-0 ${
                      isSel
                        ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)]'
                        : 'border-[var(--border-strong)] bg-[var(--bg-canvas)] text-transparent hover:border-[var(--ink-secondary)]'
                    }`}
                    aria-label={isSel ? `Deselect ${title}` : `Select ${title}`}
                  >
                    <Icon name="check" size={10} strokeWidth={2.4} />
                  </button>

                  <button
                    type="button"
                    onpointerdown={(e) => handleTabPointerDown(e, tab)}
                    onclick={(e) => e.stopPropagation()}
                    class="mt-0.5 p-0.5 rounded-sm text-[var(--ink-faint)] group-hover:text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-grab active:cursor-grabbing touch-none shrink-0"
                    title="Drag onto a sidebar channel to extract"
                    aria-label={`Drag ${title} to a channel`}
                  >
                    <Icon name="grip" size={13} />
                  </button>

                  <div class="mt-0.5 w-4 h-4 flex items-center justify-center shrink-0">
                    {#if fav}
                      <img
                        src={fav}
                        alt=""
                        onerror={() => {
                          brokenFavicons = new Set([...brokenFavicons, tab.id]);
                        }}
                        class="w-4 h-4 rounded-[3px] object-contain"
                      />
                    {:else}
                      <Icon name="globe" size={13} class="text-[var(--ink-muted)]" />
                    {/if}
                  </div>

                  <div class="min-w-0 flex-1">
                    <div class="flex items-center gap-1.5 min-w-0 flex-wrap">
                      <a
                        href={url}
                        target="_blank"
                        rel="noopener noreferrer"
                        class={`text-[13px] leading-snug truncate max-w-full hover:underline underline-offset-2 ${
                          appTab
                            ? 'text-[var(--ink-secondary)] font-normal'
                            : 'text-[var(--ink-primary)] font-medium hover:text-[var(--accent)]'
                        }`}
                      >
                        {title}
                      </a>
                      {@render openIndicator(url)}

                      {#if appTab}
                        <span class="font-mono-meta text-[10px] px-1.5 py-0.2 rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[var(--ink-muted)] shrink-0">
                          App tab
                        </span>
                      {/if}
                      {#if pinnedTab}
                        <span class="font-mono-meta text-[10px] px-1 py-0.2 rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-muted)] inline-flex items-center gap-0.5 shrink-0">
                          <Icon name="pin" size={9} />
                          <span>pinned</span>
                        </span>
                      {/if}
                      {#if tabGroupName}
                        <span class="font-mono-meta text-[10px] px-1.5 py-0.2 rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-muted)] shrink-0">
                          {tabGroupName}
                        </span>
                      {/if}
                      {#if lk?.status === 'pending'}
                        <span class="font-mono-meta text-[10px] text-[var(--ink-faint)] shrink-0">archiving…</span>
                      {/if}
                    </div>

                    <div class="font-mono-meta text-[11px] text-[var(--ink-muted)] truncate mt-0.5">
                      {tabPathDisplay(tab)}
                    </div>

                    {#if (tab.tags && tab.tags.length > 0) || addingTagItemId === tab.id}
                      <div class="mt-1.5 flex items-center flex-wrap gap-1">
                        {#each tab.tags ?? [] as tg (tg.id)}
                          {@const isAuto = tg.source === 'auto'}
                          <span
                            class={`inline-flex items-center gap-1 font-mono-meta text-[10.5px] px-1.5 py-0.2 rounded-sm ${
                              isAuto
                                ? 'border border-dashed border-[var(--border-subtle)] text-[var(--ink-secondary)]'
                                : 'bg-[var(--bg-subtle)] text-[var(--ink-secondary)]'
                            }`}
                          >
                            <TagLabel name={tg.name} />
                            <button
                              type="button"
                              onclick={() => handleRemoveSingleTag(tab, tg.name)}
                              class="text-[var(--ink-muted)] hover:text-[var(--status-danger)] cursor-pointer"
                              aria-label={`Remove tag ${tg.name}`}
                            >
                              <Icon name="x" size={9} />
                            </button>
                          </span>
                        {/each}

                        {#if addingTagItemId === tab.id}
                          <TagInput variant="tab" bind:this={inlineTagInput} bind:draft={inlineTagDraft}
                            onAdd={(tags) => handleAddSingleTag(tab, tags)} onClose={() => addingTagItemId = null} />
                        {/if}
                      </div>
                    {/if}
                  </div>

                  <div class="flex items-center gap-1 shrink-0 pt-0.5">
                    {#if lk?.article_markdown}
                      <button
                        type="button"
                        onclick={() => onOpenReader(lk)}
                        class="h-6 px-2 rounded-sm bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] border border-[var(--border-hairline)] text-[11px] font-medium text-[var(--ink-primary)] inline-flex items-center gap-1 transition cursor-pointer"
                        title="Open offline archived reader copy"
                      >
                        <Icon name="book-open" size={11} />
                        <span>Read</span>
                      </button>
                    {/if}

                    <div class="opacity-0 group-hover:opacity-100 focus-within:opacity-100 flex items-center gap-0.5 transition">
                      <select
                        use:populateMoves={moveOptions}
                        aria-label={`Move ${title} to channel`}
                        onchange={(e) => {
                          const slug = e.currentTarget.value;
                          e.currentTarget.value = '';
                          if (slug) handleMoveSingle(tab, slug);
                        }}
                        class="h-6 px-1.5 rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] font-mono-meta text-[10.5px] text-[var(--ink-secondary)] outline-none cursor-pointer max-w-[100px]"
                      >
                        <option value="">Move →</option>
                      </select>

                      <button
                        type="button"
                        onclick={() => openTags(tab)}
                        class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer"
                        title="Add tag"
                        aria-label="Add tag"
                      >
                        <Icon name="tag" size={12} />
                      </button>

                      <button
                        type="button"
                        onclick={() => handleDeleteSingle(tab)}
                        class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--status-danger)] hover:bg-[var(--status-danger-soft)] cursor-pointer"
                        title="Delete tab"
                        aria-label={`Delete ${title}`}
                      >
                        <Icon name="trash" size={12} />
                      </button>
                    </div>
                  </div>
                </article>
              {/each}
            </div>
            {/if}
          </section>
        {/each}
      {/if}
    </div>
  </div>

  <!-- Floating Bottom-Center Bulk Toolbar when >= 1 tab selected -->
  {#if selectedCount > 0}
    <div
      class="absolute bottom-3 left-1/2 -translate-x-1/2 z-30 w-max max-w-[calc(100%-24px)] rounded-xl bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] px-2.5 py-1.5 flex items-center gap-1.5 text-xs select-none animate-item-in flex-wrap"
      style="box-shadow: var(--shadow-popover);"
      role="region"
      aria-label="Bulk tab actions"
      bind:clientHeight={actionsHeight}
    >
      <span class="font-mono-meta font-medium px-1.5 tabular-nums whitespace-nowrap">
        {selectedCount} selected
      </span>

      <span class="w-px h-3.5 bg-current opacity-20 shrink-0"></span>

      <div class="inline-flex max-w-full items-center gap-1">
        <select
          bind:value={bulkMoveId}
          aria-label="Destination channel"
          class="h-6 min-w-0 px-1.5 rounded-md bg-[var(--bg-canvas)] text-[var(--ink-primary)] border border-[var(--border-subtle)] font-mono-meta text-[11px] outline-none cursor-pointer"
        >
          {#each channels as ch (ch.id)}
            <option value={ch.id}>{channelLabel(ch)}</option>
          {/each}
        </select>
        <button
          type="button"
          disabled={busyBatch || !bulkMoveSlug}
          onclick={() => extractIdsToChannel([...selectedIds], bulkMoveSlug)}
          class="h-6 px-2 rounded-md border border-current/25 hover:opacity-85 font-medium transition cursor-pointer disabled:opacity-40 whitespace-nowrap"
        >
          Extract
        </button>
      </div>

      <button type="button" disabled={busyBatch || !bulkMoveSlug} onclick={saveCollection}
        title={`Save as Reference Collection in ${channelLabel(bulkMoveSlug)}`} aria-label="Save as Reference Collection"
        class="h-6 px-2 rounded-md hover:bg-current/10 inline-flex items-center gap-1 cursor-pointer whitespace-nowrap">
        <Icon name="layers" size={13} />
        <span>Save as Reference Collection</span>
      </button>

      {#if bulkTagOpen}
        <TagInput variant="batch" onAdd={tagSelection} onClose={() => bulkTagOpen = false} />
      {:else}
        <button
          type="button"
          disabled={changingBatch}
          onclick={() => (bulkTagOpen = true)}
          class="h-6 px-2 rounded-md hover:opacity-80 inline-flex items-center gap-1 transition cursor-pointer whitespace-nowrap"
        >
          <Icon name="tag" size={12} />
          <span>Tag</span>
        </button>
      {/if}

      <button
        type="button"
        disabled={openingWindow}
        onclick={() => handleOpenInWindow()}
        class="h-6 px-2 rounded-md hover:opacity-80 inline-flex items-center gap-1 transition cursor-pointer whitespace-nowrap"
        title="Open selected tabs in a new browser window"
      >
        <Icon name="external-link" size={12} />
        <span class="hidden sm:inline">Open</span>
      </button>

      <button
        type="button"
        disabled={busyBatch}
        onclick={handleBulkDelete}
        class="h-6 px-2 rounded-md hover:opacity-80 inline-flex items-center gap-1 transition cursor-pointer whitespace-nowrap"
        title="Delete selected tabs"
      >
        <Icon name="trash" size={12} />
        <span class="hidden sm:inline">Delete</span>
      </button>

      <button
        type="button"
        onclick={clearSelection}
        class="p-1 rounded-md opacity-80 hover:opacity-100 transition cursor-pointer"
        title="Clear selection (Esc)"
        aria-label="Clear selection"
      >
        <Icon name="x" size={13} />
      </button>
    </div>
  {/if}
</div>

<style>
  .dump { container: dump / inline-size; }

  @container dump (max-width: 545px) {
    .dump header {
      height: auto;
      flex-wrap: wrap;
      row-gap: 0;
      padding-bottom: 7px;
    }
    .dump-path { height: var(--titlebar-height); }
    .dump-actions { width: 100%; justify-content: flex-end; }
    .dump-actions button { padding-inline: 6px; white-space: nowrap; }
  }

  @container toolbar (max-width: 275px) {
    .dump-actions button span { font-size: 11px; }
    .dump-actions button:not(:first-child) :global(svg) { display: none; }
  }
</style>
