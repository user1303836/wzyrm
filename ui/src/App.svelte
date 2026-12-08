<script lang="ts">
  import { onMount } from 'svelte';
  import type {
    Attachment,
    Category,
    Channel,
    GlobalLens,
    Item,
    NavTarget,
    PluginAction,
    ServerInfo,
    Tag,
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
    invokePluginAction,
    modifyItemTags,
    postItem,
    searchItems,
    updateCategory,
    updateItem,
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

  import Sidebar from './components/Sidebar.svelte';
  import ItemCard from './components/ItemCard.svelte';
  import MediaGrid from './components/MediaGrid.svelte';
  import Composer from './components/Composer.svelte';
  import CommandPalette from './components/CommandPalette.svelte';
  import ThreadDrawer from './components/ThreadDrawer.svelte';
  import Lightbox from './components/Lightbox.svelte';
  import SettingsModal from './components/SettingsModal.svelte';

  let categories = $state<Category[]>([]);
  let channels = $state<Channel[]>([]);
  let tags = $state<Tag[]>([]);
  let pluginActions = $state<PluginAction[]>([]);
  let serverInfo = $state<ServerInfo | null>(null);
  let latestSeq = $state(0);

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
  let searchOpen = $state(false);
  let settingsOpen = $state(false);
  let windowDragOver = $state(false);
  let showNewThread = $state(false);
  let newThreadTitle = $state('');
  let toast = $state<string | null>(null);

  // Reply thread drawer state
  let activeReplyParent = $state<Item | null>(null);
  let activeReplyThreadId = $state<string | null>(null);
  let threadReplies = $state<Item[]>([]);
  let sendingReply = $state(false);

  // Agent status indicator (e.g. Hermes working)
  let agentStatus = $state<{ agent: string; status: string; channel_id: string } | null>(null);

  // Lightbox state
  let lightboxEntry = $state<{ att: Attachment; item: Item } | null>(null);

  const activeChannel = $derived.by(() => {
    const nav = activeNav;
    return nav.kind === 'channel' ? channels.find((c) => c.slug === nav.slug) ?? null : null;
  });
  const activeThread = $derived.by(() => {
    const nav = activeNav;
    if (nav.kind !== 'channel' || !nav.threadId || !activeChannel) return null;
    return activeChannel.threads?.find((t) => t.id === nav.threadId) ?? null;
  });

  // Target channel when composing (falls back to #_ scratchpad if viewing a global lens)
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

  // Chronological oldest -> newest for Discord-like stream, newest -> oldest for visual Grid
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
      if (activeThread) return `${activeChannel?.slug ?? activeNav.slug} / ${activeThread.title}`;
      return `#${activeChannel?.name ?? activeNav.slug}`;
    }
    if (activeNav.kind === 'tag') return `#${activeNav.tag}`;
    const labels: Record<GlobalLens, string> = {
      everything: 'Everything',
      media: 'All Media',
      audio: 'All Audio',
      link: 'All Links',
      file: 'All Files',
      pinned: 'Pinned'
    };
    return labels[activeNav.lens];
  });

  function feedCacheKey(nav: NavTarget): string {
    if (nav.kind === 'channel') return `ch:${nav.slug}:${nav.threadId ?? ''}`;
    if (nav.kind === 'tag') return `tag:${nav.tag}`;
    return `lens:${nav.lens}`;
  }

  function showToast(msg: string) {
    toast = msg;
    setTimeout(() => {
      if (toast === msg) toast = null;
    }, 3000);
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

  async function refreshBootstrap() {
    try {
      const boot = await fetchBootstrap();
      categories = boot.categories;
      channels = boot.channels;
      tags = boot.tags;
      pluginActions = boot.plugin_actions ?? [];
      serverInfo = boot.server_info;
      latestSeq = Math.max(latestSeq, boot.latest_seq);
      isOffline = false;
      await saveCachedBootstrap(boot);
    } catch {
      isOffline = true;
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
          break; // Still offline; retry next reconnect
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

    if (nav.kind === 'lens' && nav.lens === 'media') {
      viewMode = 'grid';
    } else if (nav.kind === 'channel') {
      const ch = channels.find((c) => c.slug === nav.slug);
      viewMode = ch?.default_view === 'grid' ? 'grid' : 'stream';
      history.replaceState(null, '', `#channel/${encodeURIComponent(nav.slug)}`);
    } else if (nav.kind === 'lens') {
      viewMode = 'stream';
      history.replaceState(null, '', `#lens/${nav.lens}`);
    } else {
      viewMode = 'stream';
    }

    await loadFeed(nav);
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
      // Phase 1 Offline Capture Queue fallback (text, links, and files <= 25 MB)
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
    // Check if it belongs in current view
    const matchesCurrent =
      (activeNav.kind === 'lens' && activeNav.lens === 'everything') ||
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
    }

    if (activeReplyThreadId && it.thread_id === activeReplyThreadId) {
      const ridx = threadReplies.findIndex((x) => x.id === it.id);
      if (ridx >= 0) {
        threadReplies = threadReplies.map((x) => (x.id === it.id ? it : x));
      } else {
        threadReplies = [...threadReplies, it];
      }
    }
  }

  async function handleWSEvent(ev: WSEvent) {
    if (ev.seq > latestSeq) latestSeq = ev.seq;

    if (ev.type === 'agent.status') {
      const p = ev.payload as { agent?: string; status?: string };
      if (p?.status === 'working' && ev.channel_id) {
        agentStatus = { agent: p.agent || 'agent', status: p.status, channel_id: ev.channel_id };
      } else {
        agentStatus = null;
      }
      return;
    }

    if (ev.type === 'channel.created' || ev.type === 'channel.updated' || ev.type === 'channel.deleted' || ev.type === 'thread.created' || ev.type === 'thread.deleted') {
      await refreshBootstrap();
      return;
    }

    if (ev.type === 'item.deleted' && ev.item_id) {
      items = items.filter((x) => x.id !== ev.item_id);
      threadReplies = threadReplies.filter((x) => x.id !== ev.item_id);
      await refreshBootstrap();
      return;
    }

    if (ev.item_id && (ev.type === 'item.created' || ev.type === 'item.updated' || ev.type === 'item.tagged' || ev.type === 'attachment.ready' || ev.type === 'attachment.added' || ev.type === 'link.ready')) {
      try {
        const fresh = await fetchItem(ev.item_id);
        upsertLocalItem(fresh);
        if (activeReplyParent && activeReplyParent.id === fresh.id) {
          activeReplyParent = fresh;
        }
        if (ev.type === 'item.created' || ev.type === 'item.tagged') {
          await refreshBootstrap();
        }
      } catch {}
    }
  }

  async function openReplyThread(item: Item) {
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

  function handleWindowKeydown(e: KeyboardEvent) {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      searchOpen = !searchOpen;
    } else if ((e.metaKey || e.ctrlKey) && e.shiftKey && e.key.toLowerCase() === 'g') {
      e.preventDefault();
      viewMode = viewMode === 'stream' ? 'grid' : 'stream';
    } else if (e.key === 'Escape') {
      if (settingsOpen) settingsOpen = false;
      else if (activeReplyParent) activeReplyParent = null;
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

    // 1. Instant boot from IndexedDB cache
    loadCachedBootstrap().then((cached) => {
      if (cached) {
        categories = cached.categories;
        channels = cached.channels;
        tags = cached.tags;
        serverInfo = cached.server_info;
        latestSeq = cached.latest_seq;
      }
    });

    // 2. Live refresh + feed load
    refreshBootstrap().then(() => loadFeed(activeNav));

    // 3. WebSocket live subscription
    const disconnectWS = connectEventSocket({
      getSinceSeq: () => latestSeq,
      onEvent: handleWSEvent,
      onStatusChange: (connected) => {
        wsConnected = connected;
        if (connected) {
          isOffline = false;
          flushOfflineQueue();
        }
      }
    });

    const onOnline = () => {
      isOffline = false;
      flushOfflineQueue();
    };
    const onOffline = () => {
      isOffline = true;
    };
    window.addEventListener('online', onOnline);
    window.addEventListener('offline', onOffline);

    if ('serviceWorker' in navigator) {
      navigator.serviceWorker.register('/sw.js').catch(() => {});
    }

    return () => {
      disconnectWS();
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

<div class="h-screen w-screen flex overflow-hidden bg-[#101217] text-[#eceef4]">
  <Sidebar
    {categories}
    {channels}
    {tags}
    {activeNav}
    {wsConnected}
    {offlineCount}
    mobileOpen={mobileSidebarOpen}
    onSelect={selectNav}
    onOpenSearch={() => (searchOpen = true)}
    onOpenSettings={() => (settingsOpen = true)}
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

  <!-- Main Workspace Column -->
  <main class="flex-1 min-w-0 flex flex-col h-full relative">
    <!-- Top Header -->
    <header class="h-12 px-3 sm:px-5 border-b border-white/[0.065] bg-[#0e1016]/90 backdrop-blur-sm flex items-center justify-between gap-3 shrink-0">
      <div class="flex items-center gap-2 min-w-0">
        <button
          type="button"
          onclick={() => (mobileSidebarOpen = true)}
          class="md:hidden p-1.5 rounded-md text-[#8c94a8] hover:text-white hover:bg-white/[0.07] cursor-pointer"
          aria-label="Open channels"
        >
          ☰
        </button>

        <h1 class="text-sm font-semibold tracking-tight text-[#f2f4fa] truncate">{headerTitle}</h1>
        <span class="font-mono-meta text-[11px] text-[#666e82] hidden sm:inline">
          {filteredItems.length}
        </span>

        {#if activeChannel && !activeThread}
          <button
            type="button"
            onclick={() => (showNewThread = !showNewThread)}
            class="text-[11px] px-2 py-0.5 rounded-md bg-white/[0.05] hover:bg-white/[0.1] text-[#9aa2b5] hover:text-white transition cursor-pointer"
            title="Create standalone sub-thread (e.g. Cron: DSP)"
          >
            + Thread
          </button>
        {/if}
      </div>

      <div class="flex items-center gap-2 shrink-0">
        <!-- Quick Type Filter Pills -->
        <div class="hidden lg:flex items-center bg-[#141720] p-0.5 rounded-lg border border-white/[0.06]">
          {#each ['all', 'image', 'video', 'audio', 'link', 'file'] as tf}
            <button
              type="button"
              onclick={() => (typeFilter = tf as typeof typeFilter)}
              class={`px-2 py-0.5 rounded-md text-[11px] capitalize transition cursor-pointer ${
                typeFilter === tf
                  ? 'bg-white/[0.12] text-white font-medium'
                  : 'text-[#7f879c] hover:text-[#dce0ec]'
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
              class="text-[11px] px-2 py-1 rounded-md bg-[#7c8aff]/15 hover:bg-[#7c8aff]/25 text-[#c5ccff] cursor-pointer"
            >
              {act.label}
            </button>
          {/each}
        {/if}

        <!-- Stream / Grid Toggle -->
        <div class="flex items-center bg-[#141720] p-0.5 rounded-lg border border-white/[0.06]">
          <button
            type="button"
            onclick={() => (viewMode = 'stream')}
            class={`px-2 py-0.5 rounded-md text-[11px] transition cursor-pointer ${
              viewMode === 'stream' ? 'bg-white/[0.12] text-white font-medium' : 'text-[#7f879c] hover:text-white'
            }`}
            title="Chronological Stream"
          >
            Stream
          </button>
          <button
            type="button"
            onclick={() => (viewMode = 'grid')}
            class={`px-2 py-0.5 rounded-md text-[11px] transition cursor-pointer ${
              viewMode === 'grid' ? 'bg-white/[0.12] text-white font-medium' : 'text-[#7f879c] hover:text-white'
            }`}
            title="Visual Media Grid (⌘⇧G)"
          >
            Grid
          </button>
        </div>
      </div>
    </header>

    {#if showNewThread && activeChannel}
      <form
        onsubmit={handleCreateStandaloneThread}
        class="px-5 py-2 border-b border-white/[0.07] bg-[#12151e] flex items-center gap-2"
      >
        <input
          bind:value={newThreadTitle}
          placeholder="Sub-thread name (e.g. Cron: DSP, Hermes, Research)..."
          required
          class="flex-1 max-w-sm px-2.5 py-1 rounded-md bg-[#0b0d12] border border-white/[0.1] text-xs text-white outline-none focus:border-[#7c8aff]"
        />
        <button type="submit" class="text-xs px-3 py-1 rounded-md bg-[#7c8aff] text-[#0b0c0f] font-medium cursor-pointer">
          Create Thread
        </button>
        <button type="button" onclick={() => (showNewThread = false)} class="text-xs text-[#7c8499] hover:text-white cursor-pointer">
          Cancel
        </button>
      </form>
    {/if}

    <!-- Live Agent Working Indicator -->
    {#if agentStatus && activeChannel && agentStatus.channel_id === activeChannel.id}
      <div class="px-5 py-1.5 bg-[#7c8aff]/12 border-b border-[#7c8aff]/25 text-xs text-[#c5ccff] flex items-center gap-2">
        <span class="w-2 h-2 rounded-full bg-[#7c8aff] animate-pulse"></span>
        <span>{agentStatus.agent} is {agentStatus.status}...</span>
      </div>
    {/if}

    <!-- Feed / Grid Viewport -->
    <div class="flex-1 overflow-y-auto px-3 sm:px-5 py-4">
      {#if loadingFeed && items.length === 0}
        <div class="h-full flex items-center justify-center text-xs text-[#697185]">Loading...</div>
      {:else if filteredItems.length === 0}
        <div class="h-full flex flex-col items-center justify-center text-center px-6">
          <div class="w-11 h-11 rounded-2xl bg-white/[0.04] border border-white/[0.07] flex items-center justify-center text-lg mb-3">
            ◈
          </div>
          <div class="text-sm font-medium text-[#d8dce8]">Nothing here yet</div>
          <p class="text-xs text-[#71798e] mt-1 max-w-sm">
            Drag &amp; drop any file, paste a screenshot or URL below, or share straight from your phone.
          </p>
        </div>
      {:else if viewMode === 'grid'}
        <MediaGrid
          items={filteredItems}
          onOpenLightbox={(att, item) => (lightboxEntry = { att, item })}
          onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
        />
      {:else}
        <div class="max-w-4xl mx-auto space-y-2.5">
          {#each streamItems as it, idx (it.id)}
            {@const curDay = formatDateDivider(it.created_at)}
            {@const prevDay = idx > 0 ? formatDateDivider(streamItems[idx - 1].created_at) : null}
            {#if curDay !== prevDay}
              <div class="flex items-center gap-3 py-2">
                <div class="flex-1 h-px bg-white/[0.06]"></div>
                <span class="font-mono-meta text-[10px] uppercase tracking-wider text-[#62697d]">{curDay}</span>
                <div class="flex-1 h-px bg-white/[0.06]"></div>
              </div>
            {/if}

            <ItemCard
              item={it}
              showChannelBadge={activeNav.kind !== 'channel'}
              onOpenLightbox={(att, item) => (lightboxEntry = { att, item })}
              onOpenThread={openReplyThread}
              onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
              onClickTag={(tag) => selectNav({ kind: 'tag', tag })}
              onTogglePin={async (target) => {
                const updated = await updateItem(target.id, { pinned: !target.pinned });
                upsertLocalItem(updated);
              }}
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
                refreshBootstrap();
              }}
            />
          {/each}
        </div>
      {/if}
    </div>

    <!-- Bottom Zero-Ceremony Drop / Composer Bar -->
    <Composer
      placeholder={activeNav.kind === 'channel'
        ? `Drop into ${activeThread ? activeThread.title : `#${composeChannelSlug}`}... (paste screenshots, URLs, files, or #tags)`
        : `Quick drop into #${composeChannelSlug}... (paste screenshots, URLs, or files)`}
      {sending}
      progress={uploadProgress}
      offline={isOffline}
      bind:stagedFiles
      onSubmit={handleSendDrop}
    />

    <!-- Full-Window Drag-and-Drop Overlay -->
    {#if windowDragOver}
      <div class="pointer-events-none absolute inset-3 z-30 rounded-2xl border-2 border-dashed border-[#7c8aff] bg-[#101218]/90 backdrop-blur-xs flex flex-col items-center justify-center">
        <div class="text-2xl mb-2">⬇</div>
        <div class="text-sm font-semibold text-white">Drop into #{composeChannelSlug}</div>
        <div class="text-xs text-[#9aa2b5] mt-1">Raw uncompressed files · resumable multi-GB streaming</div>
      </div>
    {/if}

    {#if toast}
      <div class="fixed bottom-20 right-5 z-50 px-3.5 py-2 rounded-lg bg-[#1b2030] border border-[#7c8aff]/35 text-xs text-[#e6e9f2] shadow-xl">
        {toast}
      </div>
    {/if}
  </main>

  <!-- Right Inline Reply Thread Drawer -->
  <ThreadDrawer
    parentItem={activeReplyParent}
    replies={threadReplies}
    sending={sendingReply}
    offline={isOffline}
    onClose={() => (activeReplyParent = null)}
    onSendReply={handleSendReply}
    onOpenLightbox={(att, item) => (lightboxEntry = { att, item })}
    onJumpChannel={(slug) => selectNav({ kind: 'channel', slug })}
    onClickTag={(tag) => selectNav({ kind: 'tag', tag })}
    onTogglePin={async (target) => {
      const updated = await updateItem(target.id, { pinned: !target.pinned });
      upsertLocalItem(updated);
    }}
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
  />
</div>

<CommandPalette
  open={searchOpen}
  {channels}
  onClose={() => (searchOpen = false)}
  onSelectChannel={(slug) => selectNav({ kind: 'channel', slug })}
  onSelectItem={(it) => {
    if (it.channel_slug) {
      selectNav({ kind: 'channel', slug: it.channel_slug, threadId: it.thread_id ?? null });
    }
  }}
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
/>

<SettingsModal
  open={settingsOpen}
  {serverInfo}
  onClose={() => (settingsOpen = false)}
/>
