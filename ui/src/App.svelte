<script lang="ts">
  import { onMount, tick } from 'svelte';
  import type {
    Attachment,
    Category,
    Channel,
    GlobalLens,
    Item,
    NavTarget,
    PluginAction,
    ServerInfo,
    StatusResponse,
    Tag,
    UserPrefs,
    WSEvent
  } from './lib/types';
  import {
    connectEventSocket,
    createCategory,
    createChannel,
    createThread,
    deleteItem,
    fetchBootstrap,
    fetchChannelItems,
    fetchGlobalItems,
    fetchItem,
    fetchPrefs,
    fetchStatus,
    invokePluginAction,
    modifyItemTags,
    postItem,
    searchItems,
    setAuthToken,
    setHubBaseUrl,
    updateCategory,
    updateItem,
    updatePrefs,
    type UploadProgress
  } from './lib/api';
  import {
    enqueueOfflineDrop,
    listOfflineDrops,
    loadCachedBootstrap,
    loadCachedFeed,
    MAX_OFFLINE_QUEUE_BYTES,
    queuedDropToOptimisticItem,
    removeOfflineDrop,
    saveCachedBootstrap,
    saveCachedFeed
  } from './lib/offline';
  import { detectDefaultDevice, formatDateDivider } from './lib/format';
  import { applyTheme, loadSavedTheme, watchSystemTheme, type ThemeMode } from './lib/theme';
  import {
    formatComboDisplay,
    HOTKEY_DEFS,
    loadSavedHotkeys,
    matchesHotkey,
    mergeHotkeys,
    saveHotkeysLocal,
    type HotkeyMap
  } from './lib/hotkeys';
  import {
    checkLocalHub,
    clearDragCache,
    downloadAttachments,
    getHubConfig,
    isTauri,
    isTauriMacOS,
    prewarmDragAttachments,
    revealInFinder,
    saveAttachmentToDownloads
  } from './lib/native';

  import Icon from './components/Icon.svelte';
  import Sidebar from './components/Sidebar.svelte';
  import ItemCard from './components/ItemCard.svelte';
  import MediaGrid from './components/MediaGrid.svelte';
  import Composer from './components/Composer.svelte';
  import QuickFind from './components/QuickFind.svelte';
  import ThreadDrawer from './components/ThreadDrawer.svelte';
  import PinnedDrawer from './components/PinnedDrawer.svelte';
  import Lightbox from './components/Lightbox.svelte';
  import SettingsModal, { type SettingsTab } from './components/SettingsModal.svelte';
  import OnboardingModal from './components/OnboardingModal.svelte';
  import StatusStrip from './components/StatusStrip.svelte';
  import SelectionBar from './components/SelectionBar.svelte';

  const inTauri = isTauri();
  const tauriMac = isTauriMacOS();

  let categories = $state<Category[]>([]);
  let channels = $state<Channel[]>([]);
  let tags = $state<Tag[]>([]);
  let pluginActions = $state<PluginAction[]>([]);
  let serverInfo = $state<ServerInfo | null>(null);
  let statusInfo = $state<StatusResponse | null>(null);
  let latestSeq = $state(0);

  // User preferences (light default!)
  const initialTheme = loadSavedTheme();
  let themeMode = $state<ThemeMode>(initialTheme);
  let resolvedTheme = $state<'light' | 'dark'>(applyTheme(initialTheme));
  let hotkeys = $state<HotkeyMap>(loadSavedHotkeys());
  let autoDownloadXMedia = $state<boolean>(true);
  let sidebarCollapsed = $state<boolean>(false);

  let activeNav = $state<NavTarget>({ kind: 'channel', slug: '_', threadId: null });
  let viewMode = $state<'stream' | 'grid'>('stream');
  let typeFilter = $state<'all' | 'image' | 'video' | 'audio' | 'link' | 'file'>('all');

  let items = $state<Item[]>([]);
  let loadingFeed = $state(false);
  let sending = $state(false);
  let uploadProgress = $state<UploadProgress | null>(null);
  let stagedFiles = $state<File[]>([]);

  let wsConnected = $state(false);
  let isOffline = $state(typeof navigator !== 'undefined' ? !navigator.onLine : false);
  let offlineCount = $state(0);
  let flushingQueue = false;

  let mobileSidebarOpen = $state(false);
  let quickFindOpen = $state(false);
  let quickFindScope = $state<string | null>(null);
  let settingsOpen = $state(false);
  let settingsTab = $state<SettingsTab>('general');
  let onboardingOpen = $state(false);
  let autoOpenedOnboarding = $state(false);
  let windowDragOver = $state(false);
  let showNewThread = $state(false);
  let newThreadTitle = $state('');

  // Toast with optional action (e.g. Reveal in Finder)
  let toast = $state<{ msg: string; actionLabel?: string; onAction?: () => void } | null>(null);
  let toastTimer: ReturnType<typeof setTimeout> | null = null;

  // Highlighted item for Jump-to-item
  let highlightedItemId = $state<string | null>(null);
  let feedViewportEl: HTMLDivElement | undefined = $state();
  let composerRef: { focus: () => void } | undefined = $state();

  // Multi-select attachments (ordered list + fast lookup set)
  let selectedAttachments = $state<Attachment[]>([]);
  let lastSelectedAttId = $state<string | null>(null);
  const selectedIds = $derived(new Set(selectedAttachments.map((a) => a.id)));

  // Channel Pinned Drawer state (mutually exclusive with Reply Thread Drawer)
  let pinnedDrawerOpen = $state(false);
  let pinnedItems = $state<Item[]>([]);
  let loadingPinned = $state(false);

  // Reply thread drawer state
  let activeReplyParent = $state<Item | null>(null);
  let activeReplyThreadId = $state<string | null>(null);
  let threadReplies = $state<Item[]>([]);
  let sendingReply = $state(false);

  // Agent status indicator
  let agentStatus = $state<{ agent: string; status: string; channel_id: string } | null>(null);

  // Lightbox state
  let lightboxEntry = $state<{ att: Attachment; item: Item } | null>(null);

  let disconnectWS: (() => void) | null = null;

  const rightDrawerOpen = $derived(pinnedDrawerOpen || Boolean(activeReplyParent));

  const activeChannel = $derived.by(() => {
    const nav = activeNav;
    return nav.kind === 'channel' ? channels.find((c) => c.slug === nav.slug) ?? null : null;
  });

  const activeThread = $derived.by(() => {
    const nav = activeNav;
    if (nav.kind !== 'channel' || !nav.threadId || !activeChannel) return null;
    return activeChannel.threads?.find((t) => t.id === nav.threadId) ?? null;
  });

  const activeChannelPinnedCount = $derived.by(() => {
    if (!activeChannel) return 0;
    if (typeof activeChannel.pinned_count === 'number') return activeChannel.pinned_count;
    if (pinnedDrawerOpen) return pinnedItems.length;
    return items.filter((it) => it.pinned).length;
  });

  const composeChannelSlug = $derived(
    activeNav.kind === 'channel'
      ? activeNav.slug
      : channels.find((c) => c.kind === 'scratchpad')?.slug ?? channels[0]?.slug ?? '_'
  );

  const filteredItems = $derived.by(() => {
    if (typeFilter === 'all') return items;
    return items.filter((it) => {
      if (typeFilter === 'link') return (it.links?.length ?? 0) > 0;
      if (typeFilter === 'file') {
        return (it.attachments ?? []).some((a) => a.kind === 'file' || a.kind === 'document');
      }
      return (it.attachments ?? []).some((a) => a.kind === typeFilter);
    });
  });

  // Chronological oldest -> newest for stream, newest -> oldest for visual Grid
  const streamItems = $derived([...filteredItems].reverse());

  const lightboxList = $derived.by(() => {
    const list: { att: Attachment; item: Item }[] = [];
    const src = viewMode === 'grid' ? filteredItems : streamItems;
    for (const it of src) {
      for (const att of it.attachments ?? []) {
        if (att.kind === 'image' || att.kind === 'video') {
          list.push({ att, item: it });
        }
      }
    }
    return list;
  });

  const lightboxIdx = $derived(
    lightboxEntry ? lightboxList.findIndex((e) => e.att.id === lightboxEntry!.att.id) : -1
  );

  const headerTitle = $derived.by(() => {
    if (activeNav.kind === 'channel') {
      if (activeThread) return `${activeChannel?.name ?? activeNav.slug} / ${activeThread.title}`;
      return activeChannel?.name ?? activeNav.slug;
    }
    if (activeNav.kind === 'tag') return `#${activeNav.tag}`;
    const labels: Record<GlobalLens, string> = {
      everything: 'Everything',
      media: 'Media',
      audio: 'Audio',
      link: 'Links',
      file: 'Files',
      pinned: 'Pinned'
    };
    return labels[activeNav.lens];
  });

  function feedCacheKey(nav: NavTarget): string {
    if (nav.kind === 'channel') return `ch:${nav.slug}:${nav.threadId ?? ''}`;
    if (nav.kind === 'tag') return `tag:${nav.tag}`;
    return `lens:${nav.lens}`;
  }

  function showToast(msg: string, opts?: { actionLabel?: string; onAction?: () => void; durationMs?: number }) {
    if (toastTimer) clearTimeout(toastTimer);
    toast = { msg, actionLabel: opts?.actionLabel, onAction: opts?.onAction };
    toastTimer = setTimeout(() => {
      toast = null;
    }, opts?.durationMs ?? 3200);
  }

  function applyPrefsObject(prefs?: UserPrefs | null) {
    if (!prefs || typeof prefs !== 'object') return;
    if (prefs.theme === 'light' || prefs.theme === 'dark' || prefs.theme === 'system') {
      themeMode = prefs.theme;
      resolvedTheme = applyTheme(prefs.theme);
    }
    if (prefs.hotkeys && typeof prefs.hotkeys === 'object') {
      hotkeys = mergeHotkeys(prefs.hotkeys);
      saveHotkeysLocal(hotkeys);
    }
    if (typeof prefs.auto_download_x_media === 'boolean') {
      autoDownloadXMedia = prefs.auto_download_x_media;
    }
    if (typeof prefs.sidebar_collapsed === 'boolean') {
      sidebarCollapsed = prefs.sidebar_collapsed;
    }
  }

  async function persistPrefs(patch: UserPrefs) {
    try {
      await updatePrefs(patch);
    } catch {
      // Offline or older backend; localStorage fallback already updated
    }
  }

  function handleChangeTheme(mode: ThemeMode) {
    themeMode = mode;
    resolvedTheme = applyTheme(mode);
    persistPrefs({ theme: mode });
  }

  function handleToggleAutoDownloadXMedia(enabled: boolean) {
    autoDownloadXMedia = enabled;
    persistPrefs({ auto_download_x_media: enabled });
    showToast(enabled ? 'Auto-download X/Twitter media enabled' : 'Auto-download X/Twitter media disabled');
  }

  function handleUpdateHotkeys(next: HotkeyMap) {
    hotkeys = next;
    saveHotkeysLocal(next);
    persistPrefs({ hotkeys: next });
  }

  function toggleSidebar() {
    sidebarCollapsed = !sidebarCollapsed;
    persistPrefs({ sidebar_collapsed: sidebarCollapsed });
  }

  // Multi-select attachment helpers
  function toggleSelectAttachment(att: Attachment) {
    const exists = selectedAttachments.some((a) => a.id === att.id);
    if (exists) {
      selectedAttachments = selectedAttachments.filter((a) => a.id !== att.id);
    } else {
      selectedAttachments = [...selectedAttachments, att];
      lastSelectedAttId = att.id;
      if (inTauri) prewarmDragAttachments([att]);
    }
  }

  function rangeSelectAttachment(target: Attachment, scopeList: Attachment[]) {
    if (!lastSelectedAttId) {
      toggleSelectAttachment(target);
      return;
    }
    const anchorIdx = scopeList.findIndex((a) => a.id === lastSelectedAttId);
    const targetIdx = scopeList.findIndex((a) => a.id === target.id);
    if (anchorIdx < 0 || targetIdx < 0) {
      toggleSelectAttachment(target);
      return;
    }
    const [lo, hi] = anchorIdx < targetIdx ? [anchorIdx, targetIdx] : [targetIdx, anchorIdx];
    const range = scopeList.slice(lo, hi + 1);
    const merged = [...selectedAttachments];
    const seen = new Set(merged.map((a) => a.id));
    for (const a of range) {
      if (!seen.has(a.id)) {
        seen.add(a.id);
        merged.push(a);
      }
    }
    selectedAttachments = merged;
    lastSelectedAttId = target.id;
    if (inTauri) prewarmDragAttachments(range);
  }

  function clearSelection() {
    selectedAttachments = [];
    lastSelectedAttId = null;
  }

  async function handleDownloadSingleAttachment(att: Attachment) {
    if (att.source_offline) {
      showToast('Linked source is offline');
      return;
    }
    try {
      const savedPath = await saveAttachmentToDownloads(att);
      if (savedPath && inTauri) {
        showToast(`Saved ${att.filename}`, {
          actionLabel: 'Reveal',
          onAction: () => revealInFinder(savedPath),
          durationMs: 4500
        });
      } else {
        showToast(`Downloading ${att.filename}`);
      }
    } catch {
      showToast(`Failed to download ${att.filename}`);
    }
  }

  async function handleDownloadSelected() {
    if (selectedAttachments.length === 0) return;
    const count = selectedAttachments.length;
    const res = await downloadAttachments(selectedAttachments);
    if (res.lastPath && inTauri) {
      const p = res.lastPath;
      showToast(`Saved ${res.count} ${res.count === 1 ? 'file' : 'files'} to Downloads`, {
        actionLabel: 'Reveal',
        onAction: () => revealInFinder(p),
        durationMs: 4500
      });
    } else if (res.count > 0) {
      showToast(`Downloading ${count} ${count === 1 ? 'file' : 'files'}`);
    }
  }

  async function handleCopyItem(item: Item) {
    const text = item.body || item.links?.[0]?.url || item.attachments?.[0]?.filename || '';
    if (!text) return;
    try {
      await navigator.clipboard.writeText(text);
      showToast('Copied to clipboard');
    } catch {
      showToast('Copy failed');
    }
  }

  function parseInitialHash(): NavTarget | null {
    const h = location.hash.replace(/^#/, '');
    if (h.startsWith('channel/')) {
      const slug = decodeURIComponent(h.slice('channel/'.length));
      if (slug) return { kind: 'channel', slug, threadId: null };
    } else if (h.startsWith('lens/')) {
      const lens = h.slice('lens/'.length) as GlobalLens;
      return { kind: 'lens', lens };
    }
    return null;
  }

  async function refreshStatus(forceRefresh = false) {
    try {
      statusInfo = await fetchStatus(forceRefresh);
      if (typeof statusInfo.hub?.auto_download_x_media === 'boolean') {
        autoDownloadXMedia = statusInfo.hub.auto_download_x_media;
      }
    } catch {}
  }

  async function refreshBootstrap(): Promise<boolean> {
    try {
      const boot = await fetchBootstrap();
      categories = boot.categories;
      channels = boot.channels;
      tags = boot.tags;
      pluginActions = boot.plugin_actions ?? [];
      serverInfo = boot.server_info;
      if (boot.status) statusInfo = boot.status;
      if (typeof boot.status?.hub?.auto_download_x_media === 'boolean') {
        autoDownloadXMedia = boot.status.hub.auto_download_x_media;
      } else if (typeof boot.server_info?.auto_download_x_media === 'boolean') {
        autoDownloadXMedia = boot.server_info.auto_download_x_media;
      }
      if (boot.prefs) applyPrefsObject(boot.prefs);
      latestSeq = Math.max(latestSeq, boot.latest_seq);
      isOffline = false;
      await saveCachedBootstrap(boot);
      return true;
    } catch {
      isOffline = true;
      return false;
    }
  }

  async function loadPinnedForActiveChannel() {
    if (!activeChannel) {
      pinnedItems = [];
      return;
    }
    loadingPinned = true;
    try {
      pinnedItems = await fetchChannelItems(activeChannel.slug, { lens: 'pinned', limit: 100 });
    } catch {
      pinnedItems = items.filter((it) => it.pinned);
    } finally {
      loadingPinned = false;
    }
  }

  async function togglePinnedDrawer() {
    if (!activeChannel) {
      await selectNav({ kind: 'lens', lens: 'pinned' });
      return;
    }
    pinnedDrawerOpen = !pinnedDrawerOpen;
    if (pinnedDrawerOpen) {
      activeReplyParent = null; // Mutually exclusive right drawers
      await loadPinnedForActiveChannel();
    }
  }

  async function loadFeed(nav: NavTarget) {
    const key = feedCacheKey(nav);
    const cached = await loadCachedFeed(key);
    if (cached && cached.length > 0) {
      items = await mergeQueuedItems(nav, cached);
    } else {
      loadingFeed = true;
    }

    try {
      let fresh: Item[] = [];
      if (nav.kind === 'channel') {
        fresh = await fetchChannelItems(nav.slug, { threadId: nav.threadId ?? undefined, limit: 100 });
      } else if (nav.kind === 'lens') {
        fresh = await fetchGlobalItems(nav.lens, undefined, 120);
      } else if (nav.kind === 'tag') {
        fresh = await searchItems(`tag:${nav.tag}`, 100);
      }
      await saveCachedFeed(key, fresh);
      items = await mergeQueuedItems(nav, fresh);
      isOffline = false;
    } catch {
      isOffline = true;
      if (!cached) items = await mergeQueuedItems(nav, []);
    } finally {
      loadingFeed = false;
    }
  }

  async function mergeQueuedItems(nav: NavTarget, serverItems: Item[]): Promise<Item[]> {
    const queued = await listOfflineDrops();
    offlineCount = queued.length;
    const matching = queued
      .filter((q) => {
        if (nav.kind === 'lens' && nav.lens === 'everything') return true;
        if (nav.kind === 'channel') {
          return q.channelSlug === nav.slug && (q.threadId ?? null) === (nav.threadId ?? null);
        }
        return false;
      })
      .map(queuedDropToOptimisticItem)
      .reverse();
    return [...matching, ...serverItems];
  }

  async function flushOfflineQueue() {
    if (flushingQueue) return;
    flushingQueue = true;
    try {
      const queued = await listOfflineDrops();
      offlineCount = queued.length;
      if (queued.length === 0) return;

      let sentAny = false;
      for (const drop of queued) {
        try {
          await postItem(drop.channelSlug, {
            body: drop.body,
            threadId: drop.threadId,
            files: drop.files.map((f) => ({ file: f.blob, name: f.name, type: f.type }))
          });
          await removeOfflineDrop(drop.id);
          sentAny = true;
        } catch {
          break;
        }
      }
      const remaining = await listOfflineDrops();
      offlineCount = remaining.length;
      if (sentAny) {
        showToast('Synced offline queue');
        await Promise.all([refreshBootstrap(), loadFeed(activeNav)]);
      }
    } finally {
      flushingQueue = false;
    }
  }

  async function selectNav(nav: NavTarget) {
    activeNav = nav;
    typeFilter = 'all';
    showNewThread = false;
    clearSelection();

    if (nav.kind !== 'channel') {
      pinnedDrawerOpen = false;
    }

    if (nav.kind === 'lens' && nav.lens === 'media') {
      viewMode = 'grid';
    } else if (nav.kind === 'channel') {
      const ch = channels.find((c) => c.slug === nav.slug);
      viewMode = ch?.default_view === 'grid' ? 'grid' : 'stream';
      try {
        history.replaceState(null, '', `#channel/${encodeURIComponent(nav.slug)}`);
      } catch {}
    } else if (nav.kind === 'lens') {
      viewMode = 'stream';
      try {
        history.replaceState(null, '', `#lens/${nav.lens}`);
      } catch {}
    } else {
      viewMode = 'stream';
    }

    await loadFeed(nav);
    if (pinnedDrawerOpen && nav.kind === 'channel') {
      await loadPinnedForActiveChannel();
    }
  }

  async function jumpToItem(item: Item) {
    const targetSlug = item.channel_slug || channels.find((c) => c.id === item.channel_id)?.slug;
    if (targetSlug) {
      const sameChannel =
        activeNav.kind === 'channel' &&
        activeNav.slug === targetSlug &&
        (activeNav.threadId ?? null) === (item.thread_id ?? null);

      if (!sameChannel) {
        await selectNav({ kind: 'channel', slug: targetSlug, threadId: item.thread_id ?? null });
      }
    }
    typeFilter = 'all';
    if (viewMode !== 'stream') {
      viewMode = 'stream';
    }
    if (!items.some((x) => x.id === item.id)) {
      items = [item, ...items];
    }

    await tick();
    const el = feedViewportEl?.querySelector<HTMLElement>(`[data-item-id="${CSS.escape(item.id)}"]`);
    if (el) {
      el.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }
    highlightedItemId = item.id;
    setTimeout(() => {
      if (highlightedItemId === item.id) highlightedItemId = null;
    }, 1700);
  }

  async function handleSendDrop(body: string, files: File[]) {
    const slug = composeChannelSlug;
    const targetCh = channels.find((c) => c.slug === slug);
    const threadId = activeNav.kind === 'channel' ? (activeNav.threadId ?? null) : null;

    sending = true;
    uploadProgress = null;
    try {
      const created = await postItem(slug, {
        body,
        threadId,
        files: files.map((f) => ({ file: f, name: f.name, type: f.type })),
        onProgress: (p) => (uploadProgress = p)
      });
      upsertLocalItem(created);
      refreshBootstrap();
    } catch {
      const totalBytes = files.reduce((acc, f) => acc + f.size, 0);
      if (totalBytes > MAX_OFFLINE_QUEUE_BYTES) {
        showToast('Offline: files over 25 MB require an active hub connection');
      } else {
        const dropId = crypto.randomUUID?.() ?? `${Date.now()}-${Math.random()}`;
        const drop = {
          id: dropId,
          channelSlug: slug,
          channelId: targetCh?.id ?? slug,
          threadId,
          body,
          files: files.map((f) => ({ name: f.name, type: f.type, size: f.size, blob: f })),
          createdAt: new Date().toISOString(),
          sourceDevice: detectDefaultDevice()
        };
        await enqueueOfflineDrop(drop);
        offlineCount += 1;
        items = [queuedDropToOptimisticItem(drop), ...items];
        isOffline = true;
        showToast('Saved to offline queue — will sync automatically');
      }
    } finally {
      sending = false;
      uploadProgress = null;
    }
  }

  function upsertLocalItem(it: Item) {
    const matchesCurrent =
      (activeNav.kind === 'lens' && activeNav.lens === 'everything') ||
      (activeNav.kind === 'lens' && activeNav.lens === 'pinned' && it.pinned) ||
      (activeNav.kind === 'channel' &&
        (it.channel_slug === activeNav.slug || it.channel_id === activeChannel?.id) &&
        (it.thread_id ?? null) === (activeNav.threadId ?? null));

    if (matchesCurrent) {
      const idx = items.findIndex((x) => x.id === it.id);
      if (idx >= 0) {
        items = items.map((x) => (x.id === it.id ? it : x));
      } else {
        items = [it, ...items];
      }
    } else if (activeNav.kind === 'lens' && activeNav.lens === 'pinned' && !it.pinned) {
      items = items.filter((x) => x.id !== it.id);
    }

    if (activeReplyThreadId && it.thread_id === activeReplyThreadId) {
      const ridx = threadReplies.findIndex((x) => x.id === it.id);
      if (ridx >= 0) {
        threadReplies = threadReplies.map((x) => (x.id === it.id ? it : x));
      } else {
        threadReplies = [...threadReplies, it];
      }
    }

    if (pinnedDrawerOpen && activeChannel && (it.channel_id === activeChannel.id || it.channel_slug === activeChannel.slug)) {
      if (it.pinned) {
        const pidx = pinnedItems.findIndex((x) => x.id === it.id);
        pinnedItems = pidx >= 0 ? pinnedItems.map((x) => (x.id === it.id ? it : x)) : [it, ...pinnedItems];
      } else {
        pinnedItems = pinnedItems.filter((x) => x.id !== it.id);
      }
    }
  }

  async function handleTogglePin(target: Item) {
    const updated = await updateItem(target.id, { pinned: !target.pinned });
    upsertLocalItem(updated);
    refreshBootstrap();
    if (pinnedDrawerOpen) {
      loadPinnedForActiveChannel();
    }
  }

  async function handleWSEvent(ev: WSEvent) {
    if (ev.seq > latestSeq) latestSeq = ev.seq;

    if (ev.type === 'prefs.updated') {
      if (ev.payload && typeof ev.payload === 'object') {
        applyPrefsObject(ev.payload as UserPrefs);
      } else {
        fetchPrefs().then(applyPrefsObject).catch(() => {});
      }
      return;
    }

    if (ev.type === 'agent.status') {
      const p = ev.payload as { agent?: string; status?: string };
      if (p?.status === 'working' && ev.channel_id) {
        agentStatus = { agent: p.agent || 'agent', status: p.status, channel_id: ev.channel_id };
      } else {
        agentStatus = null;
      }
      return;
    }

    if (
      ev.type === 'channel.created' ||
      ev.type === 'channel.updated' ||
      ev.type === 'channel.deleted' ||
      ev.type === 'thread.created' ||
      ev.type === 'thread.deleted'
    ) {
      await refreshBootstrap();
      return;
    }

    if (ev.type === 'item.deleted' && ev.item_id) {
      items = items.filter((x) => x.id !== ev.item_id);
      threadReplies = threadReplies.filter((x) => x.id !== ev.item_id);
      pinnedItems = pinnedItems.filter((x) => x.id !== ev.item_id);
      await refreshBootstrap();
      return;
    }

    if (
      ev.item_id &&
      (ev.type === 'item.created' ||
        ev.type === 'item.updated' ||
        ev.type === 'item.tagged' ||
        ev.type === 'attachment.ready' ||
        ev.type === 'attachment.added' ||
        ev.type === 'link.ready')
    ) {
      try {
        const fresh = await fetchItem(ev.item_id);
        upsertLocalItem(fresh);
        if (activeReplyParent && activeReplyParent.id === fresh.id) {
          activeReplyParent = fresh;
        }
        if (ev.type === 'item.created' || ev.type === 'item.updated' || ev.type === 'item.tagged') {
          await refreshBootstrap();
        }
      } catch {}
    }
  }

  async function openReplyThread(item: Item) {
    pinnedDrawerOpen = false; // Mutually exclusive right drawers
    activeReplyParent = item;
    if (item.reply_thread_id) {
      activeReplyThreadId = item.reply_thread_id;
      const slug = item.channel_slug || activeChannel?.slug || '_';
      const list = await fetchChannelItems(slug, { threadId: item.reply_thread_id, limit: 100 });
      threadReplies = [...list].reverse();
    } else {
      activeReplyThreadId = null;
      threadReplies = [];
    }
  }

  async function handleSendReply(body: string, files: File[]) {
    if (!activeReplyParent) return;
    sendingReply = true;
    try {
      const slug = activeReplyParent.channel_slug || activeChannel?.slug || '_';
      let tid = activeReplyThreadId;
      if (!tid) {
        const th = await createThread(slug, {
          title: (activeReplyParent.body || 'Reply thread').slice(0, 48),
          parent_item_id: activeReplyParent.id
        });
        tid = th.id;
        activeReplyThreadId = tid;
      }
      const created = await postItem(slug, {
        body,
        threadId: tid,
        files: files.map((f) => ({ file: f, name: f.name, type: f.type }))
      });
      threadReplies = [...threadReplies, created];
      activeReplyParent = {
        ...activeReplyParent,
        reply_thread_id: tid,
        reply_count: (activeReplyParent.reply_count ?? 0) + 1
      };
      upsertLocalItem(activeReplyParent);
    } catch {
      showToast('Failed to send reply (hub unreachable)');
    } finally {
      sendingReply = false;
    }
  }

  async function handleCreateStandaloneThread(e: SubmitEvent) {
    e.preventDefault();
    if (!activeChannel || !newThreadTitle.trim()) return;
    const th = await createThread(activeChannel.slug, { title: newThreadTitle.trim() });
    newThreadTitle = '';
    showNewThread = false;
    await refreshBootstrap();
    await selectNav({ kind: 'channel', slug: activeChannel.slug, threadId: th.id });
  }

  function openSettings(tab: SettingsTab = 'general') {
    settingsTab = tab;
    settingsOpen = true;
  }

  function openQuickFind(scopeSlug: string | null = null) {
    quickFindScope = scopeSlug;
    quickFindOpen = true;
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    // Allow modals to handle their own keystrokes except Escape fallback
    const modalActive = quickFindOpen || settingsOpen || onboardingOpen || Boolean(lightboxEntry);

    for (const def of HOTKEY_DEFS) {
      const combo = hotkeys[def.id];
      if (!combo) continue;
      if (!matchesHotkey(e, combo, Boolean(def.allowInInput))) continue;

      if (def.id === 'escape') {
        if (lightboxEntry) {
          lightboxEntry = null;
          e.preventDefault();
        } else if (quickFindOpen) {
          quickFindOpen = false;
          e.preventDefault();
        } else if (onboardingOpen) {
          onboardingOpen = false;
          e.preventDefault();
        } else if (settingsOpen) {
          settingsOpen = false;
          e.preventDefault();
        } else if (selectedAttachments.length > 0) {
          clearSelection();
          e.preventDefault();
        } else if (pinnedDrawerOpen) {
          pinnedDrawerOpen = false;
          e.preventDefault();
        } else if (activeReplyParent) {
          activeReplyParent = null;
          e.preventDefault();
        }
        return;
      }

      if (modalActive) return;

      e.preventDefault();
      switch (def.id) {
        case 'quick_find':
          openQuickFind(null);
          return;
        case 'channel_find':
          openQuickFind(activeChannel?.slug ?? null);
          return;
        case 'toggle_view':
          viewMode = viewMode === 'stream' ? 'grid' : 'stream';
          return;
        case 'toggle_pinned':
          togglePinnedDrawer();
          return;
        case 'toggle_sidebar':
          toggleSidebar();
          return;
        case 'focus_composer':
          composerRef?.focus();
          return;
        case 'open_settings':
          openSettings('general');
          return;
        case 'open_hotkeys':
          openSettings('hotkeys');
          return;
      }
    }
  }

  function reconnectSocket() {
    if (disconnectWS) {
      disconnectWS();
      disconnectWS = null;
    }
    disconnectWS = connectEventSocket({
      getSinceSeq: () => latestSeq,
      onEvent: handleWSEvent,
      onStatusChange: (connected) => {
        const wasOfflineOrEmpty = isOffline || channels.length === 0;
        wsConnected = connected;
        if (connected) {
          isOffline = false;
          if (autoOpenedOnboarding) {
            onboardingOpen = false;
            autoOpenedOnboarding = false;
          }
          flushOfflineQueue();
          refreshStatus();
          if (wasOfflineOrEmpty) {
            refreshBootstrap().then((ok) => {
              if (ok) {
                loadFeed(activeNav);
                fetchPrefs().then(applyPrefsObject).catch(() => {});
              }
            });
          }
        }
      }
    });
  }

  async function handleHubReconnected() {
    clearDragCache();
    latestSeq = 0;
    const ok = await refreshBootstrap();
    if (ok) {
      await Promise.all([loadFeed(activeNav), refreshStatus()]);
      reconnectSocket();
      showToast('Connected to hub');
    }
  }

  let dragDepth = 0;
  function onWinDragEnter(e: DragEvent) {
    if (e.dataTransfer?.types.includes('Files')) {
      dragDepth++;
      windowDragOver = true;
    }
  }
  function onWinDragLeave(e: DragEvent) {
    if (e.dataTransfer?.types.includes('Files')) {
      dragDepth = Math.max(0, dragDepth - 1);
      if (dragDepth === 0) windowDragOver = false;
    }
  }
  function onWinDragOver(e: DragEvent) {
    if (e.dataTransfer?.types.includes('Files')) e.preventDefault();
  }
  function onWinDrop(e: DragEvent) {
    dragDepth = 0;
    windowDragOver = false;
    if (e.dataTransfer?.files && e.dataTransfer.files.length > 0) {
      e.preventDefault();
      stagedFiles = [...stagedFiles, ...Array.from(e.dataTransfer.files)];
    }
  }

  onMount(() => {
    const initNav = parseInitialHash();
    if (initNav) activeNav = initNav;

    const unwatchTheme = watchSystemTheme(
      () => themeMode,
      (res) => (resolvedTheme = res)
    );

    // 1. Instant boot from IndexedDB cache
    loadCachedBootstrap().then((cached) => {
      if (cached) {
        categories = cached.categories;
        channels = cached.channels;
        tags = cached.tags;
        serverInfo = cached.server_info;
        if (cached.status) statusInfo = cached.status;
        if (cached.prefs) applyPrefsObject(cached.prefs);
        latestSeq = cached.latest_seq;
      }
    });

    // 2. Sync Tauri hub config first if running in desktop app, then connect
    (async () => {
      let tauriAutostart = false;
      if (inTauri) {
        const cfg = await getHubConfig();
        if (cfg?.url) {
          setHubBaseUrl(cfg.url);
          setAuthToken(cfg.token ?? null);
        }
        tauriAutostart = Boolean(cfg?.autostart_local);
      }

      let ok = await refreshBootstrap();
      // If Tauri just auto-started local wzyrmd, give it a brief window (~2.7s) to finish binding :7433
      if (!ok && inTauri && tauriAutostart) {
        for (let attempt = 0; attempt < 6 && !ok; attempt++) {
          await new Promise((r) => setTimeout(r, 450));
          ok = await refreshBootstrap();
        }
      }

      await loadFeed(activeNav);
      if (ok) {
        refreshStatus();
        fetchPrefs().then(applyPrefsObject).catch(() => {});
      } else if (inTauri) {
        const probe = await checkLocalHub();
        if (!probe?.reachable) {
          onboardingOpen = true;
          autoOpenedOnboarding = true;
        }
      }
      reconnectSocket();
    })();

    const statusInterval = setInterval(() => {
      if (!isOffline) refreshStatus();
    }, 30000);

    const onOnline = () => {
      isOffline = false;
      flushOfflineQueue();
      refreshStatus();
    };
    const onOffline = () => {
      isOffline = true;
    };
    window.addEventListener('online', onOnline);
    window.addEventListener('offline', onOffline);

    if (
      'serviceWorker' in navigator &&
      !inTauri &&
      window.location.protocol !== 'tauri:' &&
      window.location.hostname !== 'tauri.localhost'
    ) {
      navigator.serviceWorker.register('/sw.js').catch(() => {});
    }

    return () => {
      unwatchTheme();
      clearInterval(statusInterval);
      if (disconnectWS) disconnectWS();
      window.removeEventListener('online', onOnline);
      window.removeEventListener('offline', onOffline);
    };
  });
</script>

<svelte:window
  onkeydown={handleWindowKeydown}
  ondragenter={onWinDragEnter}
  ondragleave={onWinDragLeave}
  ondragover={onWinDragOver}
  ondrop={onWinDrop}
/>

<div class="h-screen w-screen flex flex-col overflow-hidden bg-[var(--bg-canvas)] text-[var(--ink-primary)]">
  <!-- Main split workspace above bottom status strip -->
  <div class="flex-1 min-h-0 flex overflow-hidden">
    <Sidebar
      {categories}
      {channels}
      {tags}
      {activeNav}
      collapsed={sidebarCollapsed}
      mobileOpen={mobileSidebarOpen}
      {tauriMac}
      quickFindCombo={hotkeys.quick_find}
      settingsCombo={hotkeys.open_settings}
      onSelect={selectNav}
      onOpenSearch={() => openQuickFind(null)}
      onOpenSettings={() => openSettings('general')}
      onCreateChannel={async (name, icon, categoryId) => {
        const ch = await createChannel({ name, icon, category_id: categoryId });
        await refreshBootstrap();
        await selectNav({ kind: 'channel', slug: ch.slug });
      }}
      onCreateCategory={async (name) => {
        await createCategory(name);
        await refreshBootstrap();
      }}
      onToggleCategory={async (cat) => {
        await updateCategory(cat.id, { collapsed: !cat.collapsed });
        await refreshBootstrap();
      }}
      onDropItemOnChannel={async (itemId, targetSlug) => {
        try {
          await updateItem(itemId, { channel_slug: targetSlug, clear_thread: true });
          showToast(`Moved to #${targetSlug}`);
          await Promise.all([refreshBootstrap(), loadFeed(activeNav)]);
        } catch {
          showToast('Move failed');
        }
      }}
      onCloseMobile={() => (mobileSidebarOpen = false)}
    />

    <!-- Center Workspace Column -->
    <main class="flex-1 min-w-0 flex flex-col h-full relative bg-[var(--bg-canvas)]">
      <!-- Top Header (44px, crisp hairline rule, Tauri drag region + traffic-light safe padding when sidebar collapsed) -->
      <header
        data-tauri-drag-region={tauriMac ? '' : undefined}
        class={`h-[44px] pr-3 sm:pr-4 border-b border-[var(--border-hairline)] bg-[var(--bg-canvas)] flex items-center justify-between gap-2 shrink-0 select-none ${
          tauriMac && sidebarCollapsed ? 'pl-[76px]' : 'pl-3 sm:pl-4'
        }`}
      >
        <div class="flex items-center gap-1.5 min-w-0">
          <!-- Mobile sidebar button -->
          <button
            type="button"
            onclick={() => (mobileSidebarOpen = true)}
            class="md:hidden p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
            aria-label="Open channels"
          >
            <Icon name="menu" size={16} />
          </button>

          <!-- Desktop sidebar collapse/expand button -->
          <button
            type="button"
            onclick={toggleSidebar}
            class="hidden md:inline-flex p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
            title={`Toggle sidebar (${formatComboDisplay(hotkeys.toggle_sidebar)})`}
            aria-label="Toggle sidebar"
          >
            <Icon name="sidebar" size={15} />
          </button>

          <div class="flex items-center gap-1.5 min-w-[72px] ml-0.5">
            {#if activeNav.kind === 'channel'}
              <Icon name="hash" size={14} class="text-[var(--ink-muted)]" />
            {/if}
            <h1 class="text-[14.5px] font-semibold tracking-[-0.015em] text-[var(--ink-primary)] truncate">
              {headerTitle}
            </h1>
            <span class="font-mono-meta text-[11px] text-[var(--ink-muted)] hidden sm:inline ml-0.5 shrink-0">
              {filteredItems.length}
            </span>
          </div>

          {#if activeChannel && !activeThread}
            <button
              type="button"
              onclick={() => (showNewThread = !showNewThread)}
              class="ml-1 text-[11.5px] font-medium px-2 py-0.5 rounded-md bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer inline-flex items-center gap-1 shrink-0"
              title="Create standalone sub-thread"
              aria-label="Create sub-thread"
            >
              <Icon name="plus" size={12} />
              <span class={rightDrawerOpen ? 'hidden 2xl:inline' : 'inline'}>Thread</span>
            </button>
          {/if}
        </div>

        <div class="flex items-center gap-1.5 shrink-0">
          <!-- Quick Type Filter Segmented Track (hides cleanly when right drawer is open at <=1535px so header title breathes) -->
          <div
            class={`items-center bg-[var(--bg-subtle)] p-0.5 rounded-md border border-[var(--border-hairline)] ${
              rightDrawerOpen ? 'hidden 2xl:flex' : 'hidden xl:flex'
            }`}
          >
            {#each ['all', 'image', 'video', 'audio', 'link', 'file'] as tf}
              <button
                type="button"
                onclick={() => (typeFilter = tf as typeof typeFilter)}
                class={`px-2 py-0.5 rounded-sm text-[11.5px] capitalize transition cursor-pointer ${
                  typeFilter === tf
                    ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] font-medium shadow-2xs'
                    : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
                }`}
              >
                {tf}
              </button>
            {/each}
          </div>

          <!-- Plugin UI Actions (when installed) -->
          {#if activeChannel && pluginActions.filter((a) => a.scope === 'channel').length > 0}
            {#each pluginActions.filter((a) => a.scope === 'channel') as act (act.plugin + act.id)}
              <button
                type="button"
                onclick={async () => {
                  try {
                    const res = await invokePluginAction(act.plugin, act.id, {
                      channel_id: activeChannel.id,
                      channel_slug: activeChannel.slug
                    });
                    showToast(res.output || `${act.label} complete`);
                  } catch {
                    showToast(`${act.label} failed`);
                  }
                }}
                class="text-[11.5px] font-medium px-2 py-1 rounded-md bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] border border-[var(--border-subtle)] text-[var(--ink-primary)] transition cursor-pointer"
              >
                {act.label}
              </button>
            {/each}
          {/if}

          <!-- Channel Pinned Drawer Trigger -->
          {#if activeChannel}
            <button
              type="button"
              onclick={togglePinnedDrawer}
              class={`h-7 px-2 rounded-md text-[12px] font-medium inline-flex items-center gap-1.5 border transition cursor-pointer ${
                pinnedDrawerOpen
                  ? 'bg-[var(--bg-selected)] border-[var(--border-subtle)] text-[var(--ink-primary)]'
                  : 'bg-transparent border-transparent text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)]'
              }`}
              title={`Pinned items (${formatComboDisplay(hotkeys.toggle_pinned)})`}
              aria-label="Pinned items"
            >
              <Icon name={pinnedDrawerOpen ? 'pin-filled' : 'pin'} size={13} />
              <span class="hidden sm:inline">Pinned</span>
              {#if activeChannelPinnedCount > 0}
                <span class="font-mono-meta text-[10.5px] px-1 rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-primary)]">
                  {activeChannelPinnedCount}
                </span>
              {/if}
            </button>
          {/if}

          <!-- Stream / Grid Toggle -->
          <div class="flex items-center bg-[var(--bg-subtle)] p-0.5 rounded-md border border-[var(--border-hairline)]">
            <button
              type="button"
              onclick={() => (viewMode = 'stream')}
              class={`h-6 px-2 rounded-sm text-[11.5px] inline-flex items-center gap-1 transition cursor-pointer ${
                viewMode === 'stream'
                  ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] font-medium'
                  : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
              }`}
              title="Chronological Stream"
            >
              <Icon name="list" size={12} />
              <span class="hidden sm:inline">Stream</span>
            </button>
            <button
              type="button"
              onclick={() => (viewMode = 'grid')}
              class={`h-6 px-2 rounded-sm text-[11.5px] inline-flex items-center gap-1 transition cursor-pointer ${
                viewMode === 'grid'
                  ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] font-medium'
                  : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
              }`}
              title={`Visual Media Grid (${formatComboDisplay(hotkeys.toggle_view)})`}
            >
              <Icon name="grid" size={12} />
              <span class="hidden sm:inline">Grid</span>
            </button>
          </div>
        </div>
      </header>

      {#if showNewThread && activeChannel}
        <form
          onsubmit={handleCreateStandaloneThread}
          class="px-4 py-2 border-b border-[var(--border-hairline)] bg-[var(--bg-subtle)]/70 flex items-center gap-2 shrink-0"
        >
          <input
            bind:value={newThreadTitle}
            placeholder="Sub-thread name (e.g. Cron: DSP, Research)..."
            required
            class="flex-1 max-w-sm px-2.5 py-1 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-xs text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)]"
          />
          <button
            type="submit"
            class="text-xs px-3 py-1 rounded-md bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] font-medium cursor-pointer"
          >
            Create
          </button>
          <button
            type="button"
            onclick={() => (showNewThread = false)}
            class="text-xs px-2 py-1 text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
          >
            Cancel
          </button>
        </form>
      {/if}

      <!-- Live Agent Working Indicator (static, calm, no pulsing slop) -->
      {#if agentStatus && activeChannel && agentStatus.channel_id === activeChannel.id}
        <div class="px-4 py-1.5 bg-[var(--accent-soft)] border-b border-[var(--accent-border)] text-xs text-[var(--accent)] flex items-center gap-2 shrink-0">
          <Icon name="cpu" size={13} />
          <span>{agentStatus.agent} is {agentStatus.status}...</span>
        </div>
      {/if}

      <!-- Feed / Grid Viewport Wrapper (keeps SelectionBar floating cleanly above Composer regardless of Composer height) -->
      <div class="relative flex-1 min-h-0 flex flex-col">
        <div bind:this={feedViewportEl} class="flex-1 overflow-y-auto px-3 sm:px-6 py-4">
          {#if loadingFeed && items.length === 0}
            <div class="h-full flex items-center justify-center text-xs text-[var(--ink-muted)]">
              Loading...
            </div>
          {:else if filteredItems.length === 0}
            <div class="h-full flex flex-col items-center justify-center text-center px-6">
              <div class="w-10 h-10 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-muted)] mb-3">
                <Icon name="inbox" size={19} />
              </div>
              <div class="text-[15px] font-semibold tracking-[-0.015em] text-[var(--ink-primary)]">
                Nothing here yet
              </div>
              <p class="text-xs text-[var(--ink-muted)] mt-1 max-w-sm leading-relaxed">
                Drop any file, paste a screenshot or link below, or share straight from your phone.
              </p>
            </div>
          {:else if viewMode === 'grid'}
            <div class="max-w-6xl mx-auto pb-14">
              <MediaGrid
                items={filteredItems}
                {selectedIds}
                {selectedAttachments}
                onOpenLightbox={(att, item) => (lightboxEntry = { att, item })}
                onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
                onToggleSelectAttachment={toggleSelectAttachment}
                onRangeSelectAttachment={rangeSelectAttachment}
                onDownloadAttachment={handleDownloadSingleAttachment}
                onDragError={(msg) => showToast(msg)}
              />
            </div>
          {:else}
            <div class="max-w-3xl mx-auto space-y-1.5 pb-14">
              {#each streamItems as it, idx (it.id)}
                {@const curDay = formatDateDivider(it.created_at)}
                {@const prevDay = idx > 0 ? formatDateDivider(streamItems[idx - 1].created_at) : null}
                {#if curDay !== prevDay}
                  <div class="flex items-center gap-3 py-2.5">
                    <div class="flex-1 h-px bg-[var(--border-hairline)]"></div>
                    <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)]">{curDay}</span>
                    <div class="flex-1 h-px bg-[var(--border-hairline)]"></div>
                  </div>
                {/if}

                <ItemCard
                  item={it}
                  showChannelBadge={activeNav.kind !== 'channel'}
                  highlighted={highlightedItemId === it.id}
                  {selectedIds}
                  {selectedAttachments}
                  themeKey={resolvedTheme}
                  onOpenLightbox={(att, item) => (lightboxEntry = { att, item })}
                  onOpenThread={openReplyThread}
                  onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
                  onClickTag={(tag) => selectNav({ kind: 'tag', tag })}
                  onTogglePin={handleTogglePin}
                  onAddTag={async (target, tag) => {
                    const updated = await modifyItemTags(target.id, [tag]);
                    upsertLocalItem(updated);
                    refreshBootstrap();
                  }}
                  onRemoveTag={async (target, tag) => {
                    const updated = await modifyItemTags(target.id, [], [tag]);
                    upsertLocalItem(updated);
                    refreshBootstrap();
                  }}
                  onDelete={async (target) => {
                    await deleteItem(target.id);
                    items = items.filter((x) => x.id !== target.id);
                    pinnedItems = pinnedItems.filter((x) => x.id !== target.id);
                    refreshBootstrap();
                  }}
                  onToggleSelectAttachment={toggleSelectAttachment}
                  onRangeSelectAttachment={rangeSelectAttachment}
                  onDownloadAttachment={handleDownloadSingleAttachment}
                  onDragError={(msg) => showToast(msg)}
                />
              {/each}
            </div>
          {/if}
        </div>

        <!-- Floating Bottom-Center Multi-Select & Native Drag-Out Pill -->
        <SelectionBar
          selected={selectedAttachments}
          onDownloadAll={handleDownloadSelected}
          onClear={clearSelection}
          onDragError={(msg) => showToast(msg)}
        />
      </div>

      <!-- Bottom Drop / Composer Bar -->
      <Composer
        bind:this={composerRef}
        placeholder={activeNav.kind === 'channel'
          ? `Drop into ${activeThread ? activeThread.title : `#${composeChannelSlug}`}... (paste images, links, or #tags)`
          : `Quick drop into #${composeChannelSlug}... (paste images, links, or files)`}
        {sending}
        progress={uploadProgress}
        offline={isOffline}
        bind:stagedFiles
        onSubmit={handleSendDrop}
      />

      <!-- Full-Window Drag-and-Drop Overlay -->
      {#if windowDragOver}
        <div class="pointer-events-none absolute inset-3 z-30 rounded-xl border-2 border-dashed border-[var(--accent)] bg-[var(--bg-canvas)]/92 flex flex-col items-center justify-center">
          <div class="w-10 h-10 rounded-lg bg-[var(--accent-soft)] text-[var(--accent)] flex items-center justify-center mb-2.5">
            <Icon name="upload" size={20} />
          </div>
          <div class="text-sm font-semibold text-[var(--ink-primary)]">Drop into #{composeChannelSlug}</div>
          <div class="text-xs text-[var(--ink-muted)] mt-1">Raw original files · resumable multi-GB uploads</div>
        </div>
      {/if}

      {#if toast}
        <div
          class="fixed bottom-10 right-4 z-50 px-3 py-2 rounded-lg bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] text-xs flex items-center gap-2.5 animate-item-in"
          style="box-shadow: var(--shadow-popover);"
        >
          <span>{toast.msg}</span>
          {#if toast.actionLabel && toast.onAction}
            <button
              type="button"
              onclick={() => {
                toast?.onAction?.();
                toast = null;
              }}
              class="px-2 py-0.5 rounded-sm bg-white/15 hover:bg-white/25 font-medium cursor-pointer"
            >
              {toast.actionLabel}
            </button>
          {/if}
        </div>
      {/if}
    </main>

    <!-- Right Channel Pinned Drawer -->
    <PinnedDrawer
      open={pinnedDrawerOpen}
      channel={activeChannel}
      items={pinnedItems}
      loading={loadingPinned}
      {selectedIds}
      {selectedAttachments}
      onClose={() => (pinnedDrawerOpen = false)}
      onJumpItem={jumpToItem}
      onUnpin={handleTogglePin}
      onOpenLightbox={(att, item) => (lightboxEntry = { att, item })}
      onToggleSelectAttachment={toggleSelectAttachment}
      onDownloadAttachment={handleDownloadSingleAttachment}
      onDragError={(msg) => showToast(msg)}
    />

    <!-- Right Inline Reply Thread Drawer -->
    <ThreadDrawer
      parentItem={activeReplyParent}
      replies={threadReplies}
      sending={sendingReply}
      offline={isOffline}
      {selectedIds}
      {selectedAttachments}
      themeKey={resolvedTheme}
      onClose={() => (activeReplyParent = null)}
      onSendReply={handleSendReply}
      onOpenLightbox={(att, item) => (lightboxEntry = { att, item })}
      onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
      onClickTag={(tag) => selectNav({ kind: 'tag', tag })}
      onTogglePin={handleTogglePin}
      onAddTag={async (target, tag) => {
        const updated = await modifyItemTags(target.id, [tag]);
        upsertLocalItem(updated);
      }}
      onRemoveTag={async (target, tag) => {
        const updated = await modifyItemTags(target.id, [], [tag]);
        upsertLocalItem(updated);
      }}
      onDelete={async (target) => {
        await deleteItem(target.id);
        threadReplies = threadReplies.filter((x) => x.id !== target.id);
        items = items.filter((x) => x.id !== target.id);
      }}
      onToggleSelectAttachment={toggleSelectAttachment}
      onDownloadAttachment={handleDownloadSingleAttachment}
      onDragError={(msg) => showToast(msg)}
    />
  </div>

  <!-- Hermes-Inspired Persistent Bottom Status Strip -->
  <StatusStrip
    {wsConnected}
    {isOffline}
    {offlineCount}
    status={statusInfo}
    {serverInfo}
    onOpenSetup={() => {
    refreshStatus(true);
    autoOpenedOnboarding = false;
    onboardingOpen = true;
  }}
    onOpenSettings={() => openSettings('connection')}
    onOpenHotkeys={() => openSettings('hotkeys')}
  />
</div>

<QuickFind
  open={quickFindOpen}
  scopeChannelSlug={quickFindScope}
  {channels}
  recentItems={items}
  onClose={() => (quickFindOpen = false)}
  onSelectChannel={(slug) => selectNav({ kind: 'channel', slug })}
  onSelectItem={jumpToItem}
  onCopyItem={handleCopyItem}
  onDownloadAttachment={handleDownloadSingleAttachment}
  onDragError={(msg) => showToast(msg)}
/>

<Lightbox
  entry={lightboxEntry}
  hasPrev={lightboxIdx > 0}
  hasNext={lightboxIdx >= 0 && lightboxIdx < lightboxList.length - 1}
  onClose={() => (lightboxEntry = null)}
  onPrev={() => {
    if (lightboxIdx > 0) lightboxEntry = lightboxList[lightboxIdx - 1];
  }}
  onNext={() => {
    if (lightboxIdx >= 0 && lightboxIdx < lightboxList.length - 1) lightboxEntry = lightboxList[lightboxIdx + 1];
  }}
  onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
  onDownload={handleDownloadSingleAttachment}
  onDragError={(msg) => showToast(msg)}
/>

<SettingsModal
  open={settingsOpen}
  initialTab={settingsTab}
  {themeMode}
  {autoDownloadXMedia}
  {hotkeys}
  {serverInfo}
  status={statusInfo}
  {wsConnected}
  onClose={() => (settingsOpen = false)}
  onChangeTheme={handleChangeTheme}
  onToggleAutoDownloadXMedia={handleToggleAutoDownloadXMedia}
  onUpdateHotkeys={handleUpdateHotkeys}
  onOpenSetup={() => {
    refreshStatus(true);
    autoOpenedOnboarding = false;
    onboardingOpen = true;
  }}
/>

<OnboardingModal
  open={onboardingOpen}
  status={statusInfo}
  {wsConnected}
  onClose={() => {
    onboardingOpen = false;
    autoOpenedOnboarding = false;
  }}
  onConnected={handleHubReconnected}
/>
