<script lang="ts">
  import { onMount, tick, untrack } from 'svelte';
  import type { Attachment, Channel, Item, StatusResponse } from '../lib/types';
  import { channelIndex } from '../lib/channels';
  import { fetchChannelItems, fetchGlobalItems, fetchItem, searchItems, sendToClipboard } from '../lib/api';
  import { copyAttachments, copyTextWithFallback, revealAttachment } from '../lib/assetActions';
  import { detectDefaultDevice, formatBytes, formatRelativeDate } from '../lib/format';
  import { isMacPlatform } from '../lib/hotkeys';
  import { itemTitle, matchingAttachments, rememberUse, searchTerms, splitByDevice, usedTargets } from '../lib/quickFind';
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
    floating = false, scopeChannelSlug = null, initialQuery = '', channels, recentItems = [],
    recentRevision = 0, deviceName = detectDefaultDevice(), libraryId, shelf, status, onClose, onSelectChannel, onSelectItem, onPinView
  }: {
    floating?: boolean;
    scopeChannelSlug?: string | null;
    initialQuery?: string;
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
    onPinView?: (name: string, query: string) => Promise<void>;
  } = $props();

  type Hit = { key: string; item: Item; attachment?: Attachment };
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
  let used = $state.raw<Hit[]>([]);
  let results = $state.raw<Item[]>([]);
  let loading = $state(false);
  let recentError = $state(false);
  let searchError = $state(false);
  let grid = $state(false);
  let filters = $state(false);
  let pinning = $state(false);
  let pinName = $state('');
  let menu = $state(false);
  let sharing = $state.raw<ShelfTarget[] | null>(null);
  let aroundAnchor = $state.raw<Item | null>(null);
  let actionIndex = $state(0);
  let busy = $state(false);
  let notice = $state('');
  let selected = $state<string | null>(null);
  let overrides = $state<Record<string, string>>({});
  let dialog: HTMLDivElement;
  let input: HTMLInputElement;
  let list: HTMLDivElement;
  let pinInput: HTMLInputElement | undefined = $state();
  let noticeTimer: ReturnType<typeof setTimeout> | undefined;
  let disposed = false;
  let dragging = false;

  const term = $derived(query.trim());
  const search = $derived(scope && term && !/(^|\s)(in|channel):/i.test(term) ? `in:${scope} ${term}` : term);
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
    used = [];
  });

  $effect(() => {
    const slug = scopeId;
    const library = libraryId;
    void recentRevision;
    const controller = new AbortController();
    const signal = controller.signal;
    recentError = false;
    const request = slug ? fetchChannelItems(slug, { limit: 40, signal }) : fetchGlobalItems('everything', undefined, 40, { signal });
    const other = slug ? null : fetchGlobalItems('recent', undefined, 4, { signal }).catch(() => null);
    void Promise.all([request, other]).then(async ([items, arrivals]) => {
      if (signal.aborted) return;
      recents = items;
      remote = arrivals;
      if (slug) return;
      const byId = new Map(items.map((item) => [item.id, item]));
      const history = await Promise.all(usedTargets(library).map(async ({ id, attachmentId }) => {
        const item = byId.get(id) ?? await fetchItem(id, signal).catch(() => null);
        if (!item) return null;
        const attachment = attachmentId ? item.attachments?.find((att) => att.id === attachmentId) : item.attachments?.[0];
        if (attachmentId && !attachment) return null;
        return { key: `used:${id}`, item, attachment };
      }));
      if (!signal.aborted) used = history.filter((hit) => hit !== null);
    }).catch(() => {
      if (!signal.aborted) recentError = true;
    });
    return () => controller.abort();
  });

  $effect(() => {
    void search;
    results = [];
    selected = null;
    overrides = {};
    menu = false;
    if (list) list.scrollTop = 0;
  });

  $effect(() => {
    const q = search;
    void recentRevision;
    searchError = false;
    loading = Boolean(q);
    if (!q) { pinning = false; return; }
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
    }, 90);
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
    } else if (scope) {
      add(`Recent in #${scope}`, local);
    } else {
      const other = remote ?? splitByDevice(local, deviceName).other;
      const shown = new Set(other.map((item) => item.id));
      add('From other devices', other);
      add('Recently used', [], used);
      add('Recent items', local.filter((item) => !shown.has(item.id)));
    }
    return groups;
  });

  const hits = $derived(groups.flatMap((group) => group.hits));
  const keys = $derived([...channelHits.map((c) => `channel:${c.id}`), ...hits.map((hit) => hit.key)]);
  const index = $derived(Math.max(0, selected ? keys.indexOf(selected) : 0));
  const active = $derived(hits[index - channelHits.length] as Hit | undefined);
  function fileFor(hit: Hit) {
    const id = overrides[hit.key];
    return id ? hit.item.attachments?.find((file) => file.id === id) ?? hit.attachment : hit.attachment;
  }
  const target = $derived(active && fileFor(active));
  const exportFile = $derived(target ?? (active && savedRegionFile(active.item)));
  const currentChannel = $derived(channelHits[index]);
  const waiting = $derived(term ? loading : recents === null && !recentError);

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
    try {
      await run();
    } catch (err) {
      notify(err instanceof Error ? err.message : String(err));
    } finally {
      busy = false;
    }
  }

  function remember(hit: Hit, file?: Attachment) {
    rememberUse(libraryId, hit.item.id, file?.id);
  }

  async function jump(hit?: Hit, channel?: Channel) {
    if (dragging) return;
    if (hit) {
      remember(hit, fileFor(hit));
      await onSelectItem(hit.item);
    } else if (channel) {
      await onSelectChannel(channel.slug);
    } else return;
    if (!floating) onClose();
  }

  async function copied(hit: Hit, text?: string, file?: Attachment) {
    const message = file ? await copyAttachments([file])
      : text && await copyTextWithFallback(text) ? 'Copied to clipboard' : '';
    if (!message) throw new Error('Copy failed');
    remember(hit, file && hit.item.attachments?.some((att) => att.id === file.id) ? file : undefined);
    if (disposed) return;
    if (floating) onClose();
    else notify(message);
  }

  async function save(file: Attachment) {
    if (file.source_offline) throw new Error('Linked source is offline');
    const path = await saveAttachmentToDownloads(file);
    notify(`${path ? 'Saved' : 'Downloading'} ${file.filename}`);
  }

  async function addToShelf(hit: Hit, file?: Attachment) {
    await shelf.add([shelfEntry(hit.item, file)]);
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

  function pick(index: number, scroll = false) {
    if (!keys.length || menu) return;
    const next = (index + keys.length) % keys.length;
    selected = keys[next];
    if (scroll) {
      list.querySelector<HTMLElement>(`[data-qf-idx="${next}"]`)?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    }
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
    selected = hit.key;
    if (native && !file?.source_offline) {
      beginNativePointerDrag(e, () => itemDragFiles(hit.item, file), { onDragStart: () => dragging = true, onError: notify });
    }
  }

  function browserDrag(e: DragEvent, item: Item, file?: Attachment) {
    if (native || item._queued) return;
    dragging = true;
    setBrowserAttachmentDragData(e, itemDragFiles(item, file));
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
    selected = next?.key ?? null;
    input.focus();
    void tick().then(() => { if (!disposed) pick(index, true); });
  }

  function toggleActions() {
    if (!menu && active) {
      selected = active.key;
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
      else onClose();
      return;
    }
    if (command && key === 'j') { handled(); toggleActions(); return; }
    if (menu && active) {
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
    if (e.key === 'Tab') {
      const focusable = Array.from(dialog.querySelectorAll<HTMLElement>('input, button:not([disabled]):not([tabindex="-1"]), a, video'))
        .filter((el) => el.offsetWidth > 0);
      if (e.shiftKey && document.activeElement === focusable[0]) { handled(); focusable.at(-1)?.focus(); }
      else if (!e.shiftKey && document.activeElement === focusable.at(-1)) { handled(); focusable[0]?.focus(); }
      return;
    }
    if (pinning || e.target instanceof HTMLVideoElement) return;
    if (command && key === 'c') {
      if ((e.target === input && input.selectionStart !== input.selectionEnd) || window.getSelection()?.toString()) return;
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
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      handled();
      stepVertical(e.key === 'ArrowDown' ? 1 : -1);
    } else if ((e.key === 'ArrowLeft' || e.key === 'ArrowRight') && !command && !e.shiftKey) {
      const dir = e.key === 'ArrowRight' ? 1 : -1;
      const files = active?.item.attachments;
      if (e.altKey && target && files?.length) {
        handled();
        const idx = files.findIndex((file) => file.id === target?.id);
        selectAttachment(files[(idx + dir + files.length) % files.length]);
      } else if (grid || active?.key.startsWith('used:')) {
        handled();
        pick(index + dir, true);
      }
    } else if (e.key === 'Enter' && (e.target === input || e.target === document.body)) {
      handled();
      void perform(() => jump(active, currentChannel));
    }
  }

  onMount(() => {
    const previous = document.activeElement;
    input.focus();
    input.setSelectionRange(query.length, query.length);
    window.addEventListener('keydown', keydown, true);
    return () => {
      disposed = true;
      clearTimeout(noticeTimer);
      window.removeEventListener('keydown', keydown, true);
      if (!floating && previous instanceof HTMLElement) previous.focus({ preventScroll: true });
    };
  });
</script>

<div class="overlay" class:floating role="dialog" aria-label="Quick Find" aria-modal="true">
  {#if !floating}<button class="backdrop" aria-label="Dismiss Quick Find" onclick={onClose}></button>{/if}
  <div data-wzyrm-part="quick-find" bind:this={dialog} class="quick-find">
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
      {#if onPinView && search}
        <button class="tool" title="Pin view" aria-label="Pin view" aria-pressed={pinning}
          onclick={async () => { pinning = !pinning; pinName = term.slice(0, 28); await tick(); pinInput?.select(); }}>
          <Icon name="bookmark" />
        </button>
      {/if}
      <button class="tool" aria-label="Search filters" title="Search filters" aria-pressed={filters} onclick={() => filters = !filters}><Icon name="filter" /></button>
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
    {#if pinning && onPinView}
      <form class="filters" onsubmit={async (e) => {
        e.preventDefault();
        await onPinView?.(pinName.trim() || search.slice(0, 32), search);
        pinning = false;
        input.focus();
      }}>
        <input bind:this={pinInput} bind:value={pinName} aria-label="View name" placeholder="View name" />
        <button type="submit">Pin View</button>
        <button type="button" onclick={() => { pinning = false; input.focus(); }}>Cancel</button>
      </form>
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
                id={`qf-result-${i}`} data-qf-idx={i} data-attachment-id={file?.id}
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
            onclick={() => { input.focus(); void perform(action.run); }}>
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
      await onSelectItem(item);
      if (!floating) onClose();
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
