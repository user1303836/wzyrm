<script lang="ts">
  import { tabDumpCount } from '../lib/tabResume';
  import { shelfBadge, useShelfMembership } from '../lib/shelfMembership.svelte';
  import { gridPreviewSource, isSvgImage, thumbnailSource } from '../lib/imagePreview';
  import { devicePixelRatio } from 'svelte/reactivity/window';
  import { MediaQuery } from 'svelte/reactivity';
  import { marqueeVelocity, scrollStep as edgeScrollStep } from '../lib/edgeScroll';
  import { dismissDragFirst } from '../lib/layerStack';
  import { flushSync, tick, untrack } from 'svelte';
  import { registerFeedWindow } from '../lib/feedScroll';
  import {
    dayHeaderHeight, marqueeInCanvas, marqueeMode, marqueeSelection, moveInSheet, sheetAnchor, spriteCover,
    type Rect, type SheetPreferences
  } from '../lib/contactSheet';
  import {
    imageKey, imageSignature, imageSignatures, layoutStacks, stackDays, stackHeaderHeight,
    type ImageSignatures, type ImageStack, type Stacked
  } from '../lib/duplicateStacks';
  import { selectVisible } from '../lib/filesView';
  import { channelLabel } from '../lib/channels';
  import type { Attachment, AttachmentMetadataResponse, Item } from '../lib/types';
  import { matchedAttachments } from '../lib/tags';
  import AttachmentTags from './AttachmentTags.svelte';
  import ContactSheetToolbar from './ContactSheetToolbar.svelte';
  import ContactSheetTimeline from './ContactSheetTimeline.svelte';
  import { fileExtension, formatBytes, formatDuration } from '../lib/format';
  import { resolveApiUrl, resolveAssetUrl, sameOriginAuthHeaders } from '../lib/api';
  import { arenaCollections, type ArenaCollection, type OpenArena } from '../lib/arena';
  import ArenaCollectionCard from './ArenaCollectionCard.svelte';
  import {
    workspaceSelection,
    beginNativePointerDrag,
    isTauri,
    prewarmDragAttachments,
    setBrowserAttachmentDragData
  } from '../lib/native';
  import FileTypeIcon from './FileTypeIcon.svelte';
  import Icon from './Icon.svelte';
  import RichText from './RichText.svelte';
  import type { Inspection } from '../lib/inspector';

  let {
    items,
    quietMode,
    today,
    preferences,
    onPreferences,
    inspection,
    onFocusItem,
    onSelectFiles,
    selectedIds = new Set<string>(),
    selectedPosts = [],
    selectedAttachments = [],
    scrollContainer = null,
    storageAvailable = true,
    storageVolumeLabel = '',
    onReconnectStorage,
    onOpenLightbox,
    onCompare,
    onInspectAttachment,
    onOpenTabDump,
    onOpenArena,
    onJumpItem,
    onJumpChannel,
    activeTag,
    onClickTag,
    onRemoveAttachmentTag,
    onToggleSelectAttachment,
    onRangeSelectAttachment,
    onDownloadAttachment,
    onItemContextMenu,
    onAttachmentContextMenu,
    onDragError
  }: {
    items: Item[];
    quietMode: boolean;
    today?: string;
    selectedIds?: Set<string>;
    selectedPosts?: Item[];
    selectedAttachments?: Attachment[];
    scrollContainer?: HTMLElement | null;
    storageAvailable?: boolean;
    storageVolumeLabel?: string;
    onReconnectStorage?: () => Promise<void> | void;
    onOpenLightbox: (att: Attachment, item: Item) => void;
    onCompare: (att: Attachment, item: Item, reference: Attachment) => void;
    preferences: SheetPreferences;
    onPreferences: (next: SheetPreferences) => void;
    inspection: Inspection | null;
    onFocusItem: (item: Item, attachmentId?: string) => void;
    onSelectFiles: (files: Attachment[], posts?: Item[]) => void;
    onInspectAttachment: (att: Attachment, item: Item) => void;
    onOpenTabDump?: (item: Item) => void;
    onOpenArena: OpenArena;
    onJumpItem: (item: Item) => void;
    onJumpChannel: (slug: string) => void;
    activeTag?: string;
    onClickTag: (tag: string) => void;
    onRemoveAttachmentTag: (item: Item, file: Attachment, tag: string) => void;
    onToggleSelectAttachment: (att: Attachment) => void;
    onRangeSelectAttachment: (att: Attachment, scopeList: Attachment[], covers?: Map<string, string>) => void;
    onDownloadAttachment: (att: Attachment) => void;
    onItemContextMenu?: (e: MouseEvent, item: Item) => void;
    onAttachmentContextMenu?: (e: MouseEvent, att: Attachment, item: Item) => void;
    onDragError?: (msg: string) => void;
  } = $props();

  type GridTile =
    | { kind: 'arena'; key: string; item: Item; collection: ArenaCollection }
    | { kind: 'tab_dump'; key: string; item: Item }
    | { kind: 'attachment'; key: string; att: Attachment; item: Item }
    | { kind: 'link'; key: string; item: Item; title: string; domain: string; url: string; imageUrl?: string }
    | { kind: 'note'; key: string; item: Item };

  const inTauri = isTauri();
  // Each tile subscribes only to its own live change. The committed selection stays untouched until release.
  const previewSelection = $state<Record<string, boolean>>({});
  function isSelected(id: string) {
    return previewSelection[id] ?? selectedIds.has(id);
  }
  let suppressClickAfterDrag = false;
  let scrubId = $state<string | null>(null);
  let scrubX = $state(0);
  let spriteDims = $state<Record<string, { w: number; h: number }>>({});
  let failedSprites = $state<Record<string, true>>({});
  let canvas: HTMLDivElement;
  const coarsePointer = new MediaQuery('(pointer: coarse)');
  const toolbarHeight = $derived(quietMode ? 0 : coarsePointer.current ? 48 : 42);
  let width = $state(0);
  let canvasLeft = $state(0);
  let viewportHeight = $state(0);
  let windowTop = $state(0);
  let scrollStep = $state(0);
  let resizeWindow = $state.raw<Set<string>>();
  let resizeEnd = 0;
  $effect(() => () => clearTimeout(resizeEnd));
  let focused = $state('');
  let collapsed = $state.raw(new Set<string>());
  let expanded = $state.raw(new Set<string>());
  let failedMediaIds = $state<Set<string>>(new Set());
  let mediaRetryNonce = $state<Record<string, number>>({});
  let unavailableThumbnails = $state<Record<string, string>>({});
  let unavailablePreviews = $state<Record<string, string>>({});

  $effect(() => {
    if (storageAvailable && failedMediaIds.size > 0) {
      const nextRetry = { ...mediaRetryNonce };
      for (const id of failedMediaIds) {
        nextRetry[id] = (nextRetry[id] ?? 0) + 1;
      }
      mediaRetryNonce = nextRetry;
      failedMediaIds = new Set();
    }
  });

  function mediaUrlFor(url: string, attId: string): string {
    const resolved = resolveAssetUrl(url);
    const n = mediaRetryNonce[attId] ?? 0;
    if (n <= 0) return resolved;
    const sep = resolved.includes('?') ? '&' : '?';
    return `${resolved}${sep}retry=${n}`;
  }

  type ImageSource = { key: string; id: string; url: string; preview: string | null };

  function gridImage(node: HTMLImageElement, initial: ImageSource) {
    // A reversal can expose the same new row twice before the window settles.
    resizeWindow?.add(initial.key);
    let pending: HTMLImageElement | undefined;
    let current = '';
    function cancel() {
      pending?.removeAttribute('src');
      pending = undefined;
    }
    function update({ id, url, preview }: ImageSource) {
      cancel();
      // A null preview keeps the mounted bitmap during a resize or fling.
      if (preview === null && current) return;
      if (current === url) return;
      if (!current || !node.complete || !node.naturalWidth) {
        node.src = current = url;
        return;
      }
      const next = pending = new Image();
      next.src = url;
      void next.decode().then(() => {
        if (next !== pending) return;
        pending = undefined;
        node.src = current = url;
      }, () => {
        if (next !== pending) return;
        pending = undefined;
        if (preview) unavailablePreviews[id] = preview;
      });
    }
    update(initial);
    return { update, destroy: cancel };
  }

  function visualTile(att: Attachment) {
    return (att.kind === 'image' || att.kind === 'video') &&
      (!!att.preview_url || unavailableThumbnails[att.id] !== thumbnailSource(att));
  }

  function markMediaFailed(attId: string) {
    if (failedMediaIds.has(attId)) return;
    const next = new Set(failedMediaIds);
    next.add(attId);
    failedMediaIds = next;
  }

  function retryMediaAttachment(attId: string) {
    if (failedMediaIds.has(attId)) {
      const next = new Set(failedMediaIds);
      next.delete(attId);
      failedMediaIds = next;
    }
    mediaRetryNonce = { ...mediaRetryNonce, [attId]: (mediaRetryNonce[attId] ?? 0) + 1 };
  }

  function captureSpriteDims(node: HTMLImageElement, url: string) {
    let currentUrl = url;
    const record = () => {
      if (node.naturalWidth > 0 && node.naturalHeight > 0) {
        const prev = spriteDims[currentUrl];
        if (!prev || prev.w !== node.naturalWidth || prev.h !== node.naturalHeight) {
          spriteDims = { ...spriteDims, [currentUrl]: { w: node.naturalWidth, h: node.naturalHeight } };
        }
      }
    };
    if (node.complete && node.naturalWidth > 0) record();
    node.addEventListener('load', record);
    return {
      update(nextUrl: string) {
        currentUrl = nextUrl;
        if (node.complete && node.naturalWidth > 0) record();
      },
      destroy() {
        node.removeEventListener('load', record);
      }
    };
  }

  function tabDumpMeta(item: Item) {
    const meta = (item.metadata ?? {}) as Record<string, unknown>;
    const domainsCount = typeof meta.domains_count === 'number' ? meta.domains_count : 0;
    const browser = typeof meta.browser === 'string' ? meta.browser : '';
    const title = item.body?.trim() || `${String(meta.created_label || '')} Tab Dump`.trim();
    const tabLabel = tabDumpCount(item).compactLabel;
    return { title, tabLabel, domainsCount, browser };
  }

  const tiles = $derived.by(() => {
    const out: GridTile[] = [];
    for (const item of items) {
      const collections = item.matched_attachment_ids?.length ? [] : arenaCollections(item);
      for (const collection of collections) {
        out.push({ kind: 'arena', key: `arena-${item.id}-${collection.slug}`, item, collection });
      }
      if (collections.length && !item.attachments?.length) continue;
      if (item.metadata?.kind === 'tab_dump' && !item.matched_attachment_ids?.length) {
        out.push({ kind: 'tab_dump', key: `dump-${item.id}`, item });
      } else if (item.attachments && item.attachments.length > 0) {
        for (const att of matchedAttachments(item)) {
          out.push({ kind: 'attachment', key: `${item.id}-${att.id}`, att, item });
        }
      } else if (item.links && item.links.length > 0) {
        const lk = item.links[0];
        out.push({
          kind: 'link',
          key: `${item.id}-${lk.id}`,
          item,
          title: lk.title || lk.domain || lk.url,
          domain: lk.domain,
          url: lk.canonical_url || lk.url,
          imageUrl: lk.image_url
        });
      } else if (item.body) {
        out.push({ kind: 'note', key: item.id, item });
      }
    }
    return out;
  });

  const stacking = $derived(preferences.stackDuplicates);
  const groupByDate = $derived(preferences.groupByDate);
  let signatures = $state.raw<ImageSignatures>();
  const onShelf = useShelfMembership();
  let checking = $state(false);
  $effect(() => {
    checking = false;
    if (!stacking) return;
    const known = imageSignatures(tiles, untrack(() => signatures));
    signatures = known;
    if (!storageAvailable) return;
    const missing = new Map<string, Attachment>();
    for (const tile of tiles) {
      if (tile.kind !== 'attachment' || tile.item._queued) continue;
      const file = tile.att;
      if (file.kind !== 'image' || file.source_offline || !file.thumb_url || file.mime_type?.includes('svg')) continue;
      const key = imageKey(file);
      if (!known.has(key)) missing.set(key, file);
    }
    if (!missing.size) return;
    checking = true;
    const controller = new AbortController();
    const queue = missing.entries();
    const updated = new Map(known);
    async function refresh() {
      for (const [key, file] of queue) {
        if (controller.signal.aborted) return;
        // Older thumbnails can have a friendly type but no dHash, so request extraction explicitly.
        const url = resolveApiUrl(`/api/v1/attachments/${encodeURIComponent(file.id)}/metadata?refresh=1`);
        try {
          const response = await fetch(url, { headers: sameOriginAuthHeaders(url), signal: controller.signal, priority: 'low' });
          if (!response.ok) continue;
          const { attachment } = await response.json() as AttachmentMetadataResponse;
          const value = attachment?.id === file.id && imageSignature(attachment);
          if (value) updated.set(key, value);
        } catch {}
      }
    }
    void Promise.all([refresh(), refresh()]).then(() => {
      if (controller.signal.aborted) return;
      if (updated.size > known.size) signatures = updated;
      checking = false;
    });
    return () => controller.abort();
  });

  const grouped = $derived(stackDays(tiles, groupByDate, stacking, signatures, today));
  const sheet = $derived(layoutStacks(grouped, collapsed, expanded, width, preferences));
  const frames = $derived(new Map(sheet.groups.flatMap(group => group.frames.map(frame => [frame.stack.lead, frame] as const))));
  const covers = $derived.by(() => {
    const map = new Map<string, string>();
    for (const { tile } of sheet.cells) {
      const stack = tile.stack;
      if (stack && !frames.has(stack.lead)) {
        for (const file of stack.files) map.set(file.id, stack.files[0].id);
      }
    }
    return map;
  });
  const gridAttachments = $derived(sheet.cells.flatMap(cell => cell.file ? [cell.file] : []));
  const focusedCell = $derived(cellFor(focused));
  const windowThreshold = 48;
  const windowed = $derived(!!scrollContainer && sheet.cells.length > windowThreshold);
  const tabStop = $derived(focusedCell ?? sheet.cells[0]);
  const moving = $derived(!!resizeWindow || (windowed && scrollStep > 0));

  function deferPreview(cell: Rect) {
    if (moving) return true;
    if (!windowed) return false;
    const margin = preferences.size / 2;
    return cell.y + cell.height < windowTop - margin || cell.y > windowTop + viewportHeight + margin;
  }

  // Keep the full geometry for ranges, marquee and preview order. Only mount nearby cells.
  function visibleCells(cells: typeof sheet.cells) {
    if (!windowed) return cells;
    // Leave time to load the next rows even when a fling crosses several in a frame.
    const row = preferences.size + 12;
    const overscan = resizeWindow ? Math.max(240, row) : Math.min(preferences.size * 10, Math.max(480, row * 3, scrollStep * 3));
    const top = windowTop - overscan, bottom = windowTop + viewportHeight + overscan;
    const active = tabStop, post = focusedCell?.tile.item;
    const gallery = (post?.attachments?.length ?? 0) <= windowThreshold ? post : undefined;
    return cells.filter(cell => cell === active || cell.tile.item === gallery || (cell.y < bottom && cell.y + cell.height > top)
      || resizeWindow?.has(cell.tile.key)
      || (cell.tile.position === 0 && frames.has(cell.tile.key)));
  }

  function reveal(cell: typeof focusedCell) {
    if (!cell || !windowed) return;
    if (cell.y + cell.height < windowTop || cell.y > windowTop + viewportHeight) {
      flushSync(() => { windowTop = Math.max(0, cell.y - viewportHeight / 2); });
    }
  }

  $effect(() => {
    const viewport = scrollContainer;
    if (!viewport) return;
    let pending = 0, settle = 0;
    let top = viewport.scrollTop;
    windowTop = top;
    const update = () => {
      top = viewport.scrollTop;
      if (lock?.scrollTop === top) return;
      lock = undefined;
      resizeWindow = undefined;
      cancelAnimationFrame(settle);
      if (!pending) pending = requestAnimationFrame(() => {
        pending = 0;
        if (lock) return;
        scrollStep = Math.abs(top - windowTop);
        windowTop = top;
        if (scrollStep) settle = requestAnimationFrame(() => { scrollStep = 0; });
      });
    };
    const unregister = registerFeedWindow(viewport, (id, key) =>
      reveal((key && cellFor(key)) || sheet.cells.find(cell => cell.tile.item.id === id)));
    viewport.addEventListener('scroll', update, { passive: true });
    return () => {
      cancelAnimationFrame(pending);
      cancelAnimationFrame(settle);
      unregister();
      viewport.removeEventListener('scroll', update);
    };
  });
  let showStackNotice = $state(false);
  $effect(() => {
    if (!showStackNotice || checking) return;
    if (grouped.stackCount) {
      showStackNotice = false;
      return;
    }
    const timer = setTimeout(() => showStackNotice = false, 3000);
    return () => clearTimeout(timer);
  });

  function cellFor(key: string) {
    if (!key) return;
    return sheet.cells.find(cell => cell.tile.key === key) ??
      sheet.cells.find(({ tile }) => tile.position === 0 && tile.stack?.keys.includes(key));
  }

  export function visibleMedia() {
    return sheet.cells.flatMap(({ file, tile }) =>
      file && (file.kind === 'image' || file.kind === 'video') ? [{ att: file, item: tile.item }] : []);
  }

  $effect(() => {
    const viewport = scrollContainer;
    if (!viewport) return;
    const tools = toolbarHeight;
    // Quiet Mode restores the whole viewport after this layout, before the next resize callback.
    lock = undefined;
    viewportHeight = viewport.clientHeight - tools;
    width = canvas.getBoundingClientRect().width;
    const observer = new ResizeObserver(entries => {
      let available = width;
      let height = viewportHeight;
      for (const entry of entries) {
        if (entry.target === canvas) available = entry.contentRect.width;
        else height = entry.contentRect.height - tools;
      }
      if (scrubId) canvasLeft = canvas.getBoundingClientRect().left;
      if (drag) {
        measureMarquee(viewport, canvas.getBoundingClientRect());
        scheduleMarquee();
      }
      // Anchor and retain the rows from the previous viewport before changing either dimension.
      if (available > 0 && (width !== available || height !== viewportHeight)) reflow(available, height);
    });
    observer.observe(canvas);
    observer.observe(viewport);
    viewport.addEventListener('scroll', scheduleMarquee);
    return () => {
      observer.disconnect();
      viewport.removeEventListener('scroll', scheduleMarquee);
      cancelMarquee();
    };
  });

  // Re-picking the center on every input would follow a different photo at each column break.
  let lock: { key: string; offset: number; scrollTop: number } | undefined;

  function reflow(available: number, height: number, next?: SheetPreferences) {
    const viewport = scrollContainer;
    if (width !== available || height !== viewportHeight || (next && next.size !== preferences.size)) {
      // Keep the starting rows alive if the drag reverses across a column break.
      resizeWindow ??= new Set(windowed ? visibleCells(sheet.cells).map(cell => cell.tile.key) : []);
      clearTimeout(resizeEnd);
      resizeEnd = window.setTimeout(() => { resizeWindow = undefined; }, 110);
    }
    if (viewport && !lock) {
      const { scrollTop } = viewport;
      const anchor = sheetAnchor(sheet.cells, focusedCell, { x: 0, y: scrollTop, width, height: viewportHeight });
      lock = anchor ? { key: anchor.tile.key, offset: anchor.y + anchor.height / 2 - scrollTop, scrollTop }
        : { key: '', offset: 0, scrollTop };
    }
    viewportHeight = height;
    width = available;
    if (next) onPreferences(next);
    const current = lock;
    if (!viewport || !current?.key) return;
    const moved = cellFor(current.key);
    if (!moved) return;
    // Move the virtual window and scroll together, while the observer's layout is still clean.
    const target = Math.max(0, moved.y + moved.height / 2 - current.offset);
    windowTop = target;
    viewport.scrollTop = target;
    current.scrollTop = viewport.scrollTop;
    if (target > current.scrollTop + 1) {
      // Near the end, the destination may not exist until the taller sheet is mounted.
      flushSync();
      viewport.scrollTop = target;
      windowTop = current.scrollTop = viewport.scrollTop;
    }
  }

  function changePreferences(change: Partial<SheetPreferences>) {
    showStackNotice = change.stackDuplicates === true || (change.stackDuplicates === false && !grouped.stackCount)
      || (stacking && change.groupByDate !== undefined);
    if (change.stackDuplicates === false || change.groupByDate !== undefined) expanded = new Set();
    extension = undefined;
    reflow(width, viewportHeight, { ...preferences, ...change });
  }

  async function toggleStack(stack: ImageStack) {
    const viewport = scrollContainer;
    const frame = frames.get(stack.lead);
    const top = frame?.y ?? cellFor(stack.lead)?.y ?? 0;
    const offset = top - (viewport?.scrollTop ?? 0);
    const next = new Set(expanded);
    for (const key of stack.keys) {
      if (frame) next.delete(key);
      else next.add(key);
    }
    extension = undefined;
    lock = undefined;
    expanded = next;
    await tick();
    if (!canvas?.isConnected) return;
    const lead = cellFor(stack.lead);
    if (!lead) return;
    const moved = frames.get(stack.lead) ?? lead;
    if (viewport) {
      const room = viewportHeight - Math.min(moved.height, lead.height + stackHeaderHeight);
      viewport.scrollTop = moved.y - Math.max(0, Math.min(offset, room));
    }
    canvas.querySelector<HTMLElement>(`[data-sheet-cell="${CSS.escape(stack.lead)}"] .target`)?.focus({ preventScroll: true });
  }

  function toggleDay(key: string) {
    lock = undefined;
    extension = undefined;
    const next = new Set(collapsed);
    if (!next.delete(key)) next.add(key);
    collapsed = next;
  }

  function focusTile(tile: GridTile, e: FocusEvent) {
    lock = undefined;
    focused = tile.key;
    if (!extension && e.target instanceof Element && e.target.matches('[data-browse-target]:focus-visible:not(:active)')) {
      onFocusItem(tile.item, tile.kind === 'attachment' ? tile.att.id : undefined);
    }
  }

  function inspectTile(e: MouseEvent, tile: GridTile) {
    if (!inspection || e.detail !== 1 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return false;
    focused = tile.key;
    onFocusItem(tile.item, tile.kind === 'attachment' ? tile.att.id : undefined);
    return true;
  }

  export function focusedFile() {
    return focusedCell?.file;
  }

  export function count() {
    return tiles.length;
  }

  let extension: { start: number; base: Attachment[] } | undefined;

  export function escapeLayer() {
    if (drag) return cancelMarquee;
    const stack = focusedCell?.tile.stack;
    return stack && frames.has(stack.lead) && canvas.contains(document.activeElement) ? () => { void toggleStack(stack); } : undefined;
  }

  export function handleKey(e: KeyboardEvent) {
    const i = focusedCell ? sheet.cells.indexOf(focusedCell) : -1;
    const file = focusedCell?.file;
    const tile = focusedCell?.tile;
    if (e.key === 'Enter' && tile?.stack && tile.position === 0) {
      if (!e.repeat) void toggleStack(tile.stack);
      return true;
    }
    if (file && (e.key === 'x' || (e.key === ' ' && e.shiftKey))) {
      if (!e.repeat) onToggleSelectAttachment(file);
      extension = undefined;
      return true;
    }
    if (focusedCell && file && e.key === ' ' && file.kind !== 'image' && file.kind !== 'video') {
      if (!e.repeat) openFile(file, focusedCell.tile.item);
      return true;
    }
    if (!['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Home', 'End'].includes(e.key)) return false;
    const next = moveInSheet(sheet.cells, i, e.key);
    const cell = sheet.cells[next];
    if (!cell) return false;
    if (e.shiftKey) {
      if (!extension || !selectedIds.size) extension = { start: Math.max(i, 0), base: selectedAttachments };
      const { start, base } = extension;
      const range = sheet.cells.slice(Math.min(start, next), Math.max(start, next) + 1);
      const files = new Map(base.map(att => [att.id, att]));
      for (const { file } of range) if (file) files.set(file.id, file);
      onSelectFiles([...files.values()], selectedPosts);
    } else extension = undefined;
    reveal(cell);
    const target = canvas.querySelector<HTMLElement>(
      `[data-sheet-cell="${CSS.escape(cell.tile.key)}"] :is(button, a)`
    );
    target?.focus({ preventScroll: true });
    if (e.key === 'Home') scrollContainer?.scrollTo({ top: cell.y - dayHeaderHeight });
    else target?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    return true;
  }

  function handlePointerDown(e: PointerEvent, item: Item, file?: Attachment) {
    if (drag || !inTauri || item._queued || file?.source_offline) return;
    const { files, workspace } = workspaceSelection(file ?? item, selectedAttachments, selectedPosts, item.thread_id);
    beginNativePointerDrag(e, () => files, { workspace, onError: onDragError });
  }

  function handleDragStart(e: DragEvent, item: Item, file?: Attachment) {
    if (drag || inTauri || item._queued) return e.preventDefault();
    const { files, workspace } = workspaceSelection(file ?? item, selectedAttachments, selectedPosts, item.thread_id);
    setBrowserAttachmentDragData(e, files, workspace);
  }

  function openFile(file: Attachment, item: Item) {
    if (visualTile(file)) onOpenLightbox(file, item);
    else onInspectAttachment(file, item);
  }

  function handleMediaClick(e: MouseEvent, att: Attachment, tile: GridTile, stack?: ImageStack) {
    if (e.shiftKey) onRangeSelectAttachment(att, gridAttachments, covers);
    else if (e.metaKey || e.ctrlKey) onToggleSelectAttachment(att);
    else if (stack && !frames.has(stack.lead)) void toggleStack(stack);
    else if (!inspectTile(e, tile)) openFile(att, tile.item);
  }

  type Picked = Attachment | Item;
  const selectable = $derived(sheet.cells.map(({ x, y, width, height, file, tile }) => ({
    x, y, width, height, file: tile.item._queued ? undefined : file ?? tile.item
  })));
  let marquee = $state.raw<Rect>();
  let drag: {
    id: number; capture: HTMLElement; controller: AbortController;
    startX: number; startY: number; clientX: number; clientY: number;
    original: Picked[]; picks: Picked[]; ids: Set<string>; mode: ReturnType<typeof marqueeMode>; onTile: boolean;
    bounds: Rect; top: number; bottom: number; lastTime: number; remainder: number;
  } | undefined;
  let frame = 0;

  function measureMarquee(viewport: HTMLElement, bounds: DOMRect) {
    if (!drag) return;
    const visible = viewport.getBoundingClientRect();
    drag.top = visible.top + toolbarHeight;
    drag.bottom = visible.bottom;
    drag.bounds = { x: bounds.left, y: bounds.top + viewport.scrollTop, width: bounds.width, height: bounds.height };
  }

  function startMarquee(e: PointerEvent) {
    if (!e.isPrimary || e.button !== 0 || e.pointerType === 'touch' || !(e.target instanceof Element) || !scrollContainer) return;
    if (drag) cancelMarquee();
    suppressClickAfterDrag = false;
    extension = undefined;
    const cell = e.target.closest('[data-sheet-cell]');
    const control = e.target.closest<HTMLElement>('button, a, input, [data-browse-nav]');
    if (cell) {
      if (!(e.shiftKey || e.altKey || e.metaKey || e.ctrlKey)) return;
      if (control && cell.querySelector('.attachment') && !control.matches('[data-attachment-id]')) return;
    } else if (control) return;
    e.preventDefault();
    // Capture on the original button so a stationary modified click still selects a range.
    const capture = control ?? e.currentTarget as HTMLElement;
    control?.focus({ preventScroll: true });
    const bounds = canvas.getBoundingClientRect();
    const original = [...selectedAttachments, ...selectedPosts];
    drag = {
      id: e.pointerId, capture, controller: new AbortController(), bounds, top: 0, bottom: 0,
      startX: e.clientX - bounds.left, startY: e.clientY - bounds.top,
      clientX: e.clientX, clientY: e.clientY, original, picks: original, ids: selectedIds,
      mode: marqueeMode(e), onTile: !!cell, lastTime: 0, remainder: 0
    };
    measureMarquee(scrollContainer, bounds);
    capture.setPointerCapture(e.pointerId);
    dismissDragFirst(cancelMarquee, drag.controller.signal);
  }

  function scheduleMarquee() {
    if (drag && suppressClickAfterDrag && !frame) frame = requestAnimationFrame(paintMarquee);
  }

  $effect(() => {
    // Late image dimensions can repack rows without resizing the canvas.
    void sheet.cells;
    scheduleMarquee();
  });

  function paintMarquee(now?: number) {
    frame = 0;
    if (!drag || !scrollContainer) return;
    let scrollTop = scrollContainer.scrollTop;
    const velocity = marqueeVelocity(drag.clientY, drag.top, drag.bottom);
    if (now && velocity) {
      const delta = edgeScrollStep(velocity, now, drag.lastTime) + drag.remainder;
      const before = scrollTop;
      const step = Math.trunc(delta);
      drag.remainder = delta % 1;
      drag.lastTime = now;
      if (step) scrollContainer.scrollTop = before + step;
      scrollTop = scrollContainer.scrollTop;
      if (!step || scrollTop !== before) scheduleMarquee();
    } else {
      drag.lastTime = drag.remainder = 0;
    }
    const rect = marqueeInCanvas(drag, drag.clientX, drag.clientY, drag.bounds, scrollTop);
    marquee = rect;
    const next = marqueeSelection(selectable, rect, drag.original, drag.mode);
    const previous = drag.ids;
    if (next.length === previous.size && next.every(file => previous.has(file.id))) return;
    const ids = new Set(next.map(file => file.id));
    for (const id of previous) if (!ids.has(id)) previewSelection[id] = false;
    for (const id of ids) if (!previous.has(id)) previewSelection[id] = true;
    drag.ids = ids;
    drag.picks = next;
  }

  function moveMarquee(e: PointerEvent) {
    if (!drag || e.pointerId !== drag.id) return;
    if (!suppressClickAfterDrag && Math.hypot(e.clientX - drag.clientX, e.clientY - drag.clientY) < 4) return;
    drag.clientX = e.clientX;
    drag.clientY = e.clientY;
    suppressClickAfterDrag = true;
    scheduleMarquee();
  }

  function selectPicks(picks: (Picked | undefined)[]) {
    const files = new Map<string, Attachment>(), posts = new Map<string, Item>();
    for (const pick of picks) {
      if (!pick) continue;
      if ('item_id' in pick) files.set(pick.id, pick);
      else posts.set(pick.id, pick);
    }
    onSelectFiles([...files.values()], [...posts.values()]);
  }

  export function selectAll() {
    extension = undefined;
    selectPicks([...selectedAttachments, ...selectedPosts, ...selectable.map(cell => cell.file)]);
  }

  function finishMarquee(e: PointerEvent) {
    if (!drag || e.pointerId !== drag.id) return;
    moveMarquee(e);
    if (suppressClickAfterDrag) {
      cancelAnimationFrame(frame);
      paintMarquee();
      selectPicks(drag.picks);
    } else if (!drag.onTile) onSelectFiles([]);
    cancelMarquee();
  }

  function cancelMarquee(e?: PointerEvent | FocusEvent) {
    if (!drag || (e && 'pointerId' in e && e.pointerId !== drag.id)) return;
    const { capture, id, controller } = drag;
    drag = undefined;
    controller.abort();
    if (capture.hasPointerCapture(id)) capture.releasePointerCapture(id);
    cancelAnimationFrame(frame);
    frame = 0;
    marquee = undefined;
    for (const id of Object.keys(previewSelection)) delete previewSelection[id];
  }
</script>

<svelte:window onblur={cancelMarquee} onpointerdown={() => lock = undefined}
  onkeyup={(e) => { if (e.key === 'Shift') extension = undefined; }} />

<div class="sheet" class:quiet={quietMode} data-wzyrm-part="contact-sheet" data-layout={preferences.layout}
  data-group-by-date={groupByDate} data-stack-duplicates={stacking}
  data-spacing={preferences.spacing} style:--toolbar-height={`${toolbarHeight}px`} style:--stack-header={`${stackHeaderHeight}px`}>
  {#if !quietMode}
    <div class="sticky-tools">
      <ContactSheetToolbar {preferences} stackCount={grouped.stackCount} onChange={changePreferences} />
      {#if showStackNotice && !grouped.stackCount}
        <div class="stack-notice" role="status">
          {#if !stacking}
            Stacking off
          {:else if checking}
            Checking older images…
          {:else if groupByDate && grouped.days.length > 1}
            No similar images within each day
            <button type="button" onclick={() => changePreferences({ groupByDate: false })}>Check across dates</button>
          {:else}
            No similar images on this sheet
          {/if}
        </div>
      {/if}
      {#if scrollContainer && sheet.groups.length > 1 && viewportHeight > 72 && sheet.height > viewportHeight}
        <ContactSheetTimeline groups={sheet.groups} scroller={scrollContainer} height={viewportHeight} />
      {/if}
    </div>
  {/if}
  <div class="surface" role="group" aria-label="Contact sheet" class:selecting={!!marquee} class:has-selection={selectedIds.size > 0}
    onpointerdowncapture={startMarquee}
    oncontextmenucapture={(e) => {
      if (drag && e.ctrlKey && e.button === 0) {
        e.preventDefault();
        e.stopPropagation();
      }
    }}
    onpointermove={moveMarquee}
    onpointerup={finishMarquee}
    onlostpointercapture={cancelMarquee}
    onpointercancel={cancelMarquee}
    onclickcapture={(e) => {
      if (suppressClickAfterDrag && e.detail) {
        e.preventDefault();
        e.stopPropagation();
      }
    }}>
    <div class="canvas" bind:this={canvas} style:min-height={`${sheet.height}px`}>
      {#each sheet.groups as group (group.key)}
        <section data-grid-date-group={groupByDate ? group.key : undefined} data-grid-date-label={group.label || undefined} style:height={`${group.height}px`}>
          {#if groupByDate}
            <h2 style:height={`${dayHeaderHeight}px`}>
              <button type="button" aria-expanded={!collapsed.has(group.key)} onclick={() => toggleDay(group.key)}>
                <Icon name={collapsed.has(group.key) ? 'chevron-right' : 'chevron-down'} size={14} />
                {group.label}
                <span class="count font-mono-meta">{group.count}</span>
              </button>
            </h2>
          {/if}
          {#each visibleCells(group.cells) as cell (cell.tile.key)}
            {@const tile = cell.tile}
            {@const stack = tile.stack}
            {@const frame = stack && frames.get(stack.lead)}
            {#if stack && frame && tile.position === 0}
              {@const allSelected = stack.files.every(file => isSelected(file.id))}
              <div class="stack-frame" data-wzyrm-part="media-stack" style:top={`${frame.y}px`} style:height={`${frame.height}px`}>
                <div class="stack-header" role="group" aria-label="Expanded stack"
                  data-browse-nav onfocusin={(e) => focusTile(tile, e)}>
                  <button type="button" aria-expanded="true" onclick={() => toggleStack(stack)}>
                    <Icon name="chevron-up" size={14} />Collapse stack
                  </button>
                  <span>{stack.files.length} {stack.exact ? 'identical' : 'similar'}</span>
                  <button type="button" aria-label={allSelected ? 'Deselect stack' : 'Select all in stack'}
                    title={allSelected ? 'Deselect stack' : 'Select all in stack'} aria-pressed={allSelected}
                    onclick={() => onSelectFiles(selectVisible(selectedAttachments, stack.files, allSelected), selectedPosts)}>
                    <Icon name="check-circle" size={14} /><span>{allSelected ? 'Deselect' : 'Select all'}</span>
                  </button>
                  <button type="button" aria-label={`Compare cover with ${stack.compare.filename}`}
                    title={`Compare ${stack.files[0].filename} and ${stack.compare.filename}`}
                    onclick={() => onCompare(stack.files[0], tile.item, stack.compare)}>
                    <Icon name="compare" size={14} /><span>Compare</span>
                  </button>
                </div>
              </div>
            {/if}
            <div data-wzyrm-part="media-tile" data-sheet-cell={tile.key} data-item-id={tile.item.id} role="group" class="cell"
              {@attach cell.width >= (cell.file?.kind === 'video' ? 92 : 56) && cell.height >= 56 && onShelf(tile.item.id, cell.file?.id) ? shelfBadge({
                visual: !!cell.file && visualTile(cell.file), video: cell.file?.kind === 'video', stacked: !!stack && !frame
              }) : undefined}
              class:stacked={!!stack && !frame}
              data-stack-id={stack ? stack.lead : undefined}
              class:selected={isSelected(cell.file?.id ?? tile.item.id)}
              aria-current={inspection?.item.id === tile.item.id && inspection.attachmentId == cell.file?.id ? 'true' : undefined}
              style={`left:${cell.x}px;top:${cell.y}px;width:${cell.width}px;height:${cell.height}px`}
              draggable={tile.kind !== 'attachment' && !inTauri && !tile.item._queued}
              onpointerdown={(e) => { if (tile.kind !== 'attachment') handlePointerDown(e, tile.item); }}
              ondragstart={(e) => { if (tile.kind !== 'attachment') handleDragStart(e, tile.item); }}
              onfocusin={(e) => focusTile(tile, e)}>
              {@render content(cell)}
            </div>
          {/each}
        </section>
      {/each}
      {#if marquee}
        <div class="marquee" data-wzyrm-part="marquee" data-sheet-marquee style:transform={`translate3d(${marquee.x}px, ${marquee.y}px, 0)`}
          style:--w={`${marquee.width}px`} style:--h={`${marquee.height}px`}></div>
      {/if}
    </div>
  </div>
</div>

{#snippet content(cell: Rect & { tile: Stacked<GridTile> })}
  {@const tile = cell.tile}
  {#if tile.kind === 'arena'}
    <div role="group" class="h-full" data-arena-tile={tile.item.id} oncontextmenu={(e) => onItemContextMenu?.(e, tile.item)}>
      <ArenaCollectionCard item={tile.item} collection={tile.collection} onOpen={onOpenArena} tile />
    </div>
  {:else if tile.kind === 'tab_dump'}
    {@const td = tabDumpMeta(tile.item)}
    {@const compact = cell.width < 178 || cell.height < 148}
    <div class="group w-full h-full flex flex-col">
      <div class="mx-3 h-[5px] rounded-t-[5px] border border-b-0 border-[var(--border-subtle)] bg-[var(--bg-subtle)] group-hover:border-[var(--border-strong)] transition-colors shrink-0"></div>
      <button
        type="button"
        data-tab-dump-tile={tile.item.id} data-browse-target
        title={td.title}
        class:compact-dump={compact}
        oncontextmenu={(e) => onItemContextMenu?.(e, tile.item)}
        onclick={(e) => {
          if (inspectTile(e, tile)) return;
          if (onOpenTabDump) onOpenTabDump(tile.item);
          else if (tile.item.channel_slug) onJumpChannel(tile.item.channel_slug);
        }}
        class="flex-1 min-h-0 w-full rounded-lg border border-[var(--border-subtle)] border-t-2 border-t-[var(--accent)] bg-[var(--bg-elevated)] hover:border-[var(--border-strong)] hover:border-t-[var(--accent)] p-3 flex flex-col justify-between text-left transition-colors cursor-pointer overflow-hidden"
      >
        {#if !compact}
          <div class="flex items-center justify-between gap-1.5">
            <span class="inline-flex items-center gap-1 font-mono-meta text-[10px] font-medium tracking-[0.05em] uppercase text-[var(--accent)]">
              <Icon name="app-window" size={12} />
              <span>Tab Dump</span>
            </span>
            {#if td.browser}
              <span class="font-mono-meta text-[10px] text-[var(--ink-muted)] truncate max-w-[92px]">
                {td.browser}
              </span>
            {/if}
          </div>
        {/if}

        <div class="my-auto py-1 space-y-1.5 min-w-0 w-full">
          <div class="text-[13px] font-semibold tracking-[-0.01em] leading-snug text-[var(--ink-primary)] line-clamp-2">
            {td.title}
          </div>
          <div class="font-mono-meta text-[11px] text-[var(--ink-secondary)] tabular-nums">
            {td.tabLabel}{#if !compact && td.domainsCount > 0} · {td.domainsCount} {td.domainsCount === 1 ? 'domain' : 'domains'}{/if}
          </div>
        </div>

        {#if !compact}
          <div class="pt-2 border-t border-[var(--border-hairline)] flex items-center justify-between gap-1.5">
            <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">
              {#if tile.item.channel_slug}{channelLabel(tile.item.channel_slug)}{/if}
            </span>
            <span class="inline-flex items-center gap-0.5 text-[11px] font-medium text-[var(--ink-secondary)] group-hover:text-[var(--ink-primary)] shrink-0">
              <span>Open</span>
              <Icon name="arrow-right" size={11} />
            </span>
          </div>
        {/if}
      </button>
    </div>
  {:else if tile.kind === 'attachment'}
    {@const att = tile.att}
    {@const stack = tile.stack}
    {@const folded = stack && !frames.has(stack.lead)}
    {@const visual = visualTile(att)}
    {@const thumbnail = thumbnailSource(att)}
    {@const preview = thumbnail && unavailableThumbnails[att.id] !== thumbnail && deferPreview(cell)
      ? null : gridPreviewSource(att, cell.width, cell.height, devicePixelRatio.current ?? 1, !!stack && preferences.layout === 'justified')}
    {@const sharp = preview === unavailablePreviews[att.id] ? '' : preview}
    {@const source = sharp || thumbnail}
    {@const short = cell.height < 96}
    {@const isSel = isSelected(att.id)}
    <div class="attachment" class:visual class:short class:in-stack={!!stack} oncontextmenu={(e) => onAttachmentContextMenu?.(e, att, tile.item)}
      role="group" aria-label={att.filename}>
      {#if !storageAvailable && failedMediaIds.has(att.id)}
        {@const message = `On ${storageVolumeLabel || 'external storage'} (unavailable)`}
        {@const compact = cell.width < 160 || cell.height < 150 || !!stack}
        {@const icons = cell.width < 80 || (stack && cell.width < 132)}
        <div data-media-nas-offline={att.id} class="offline" class:compact title={message}>
          {#if !compact}
            <Icon name="hard-drive" size={16} />
            <span>{message}</span>
          {:else if cell.width >= 72 && cell.height >= (stack ? 96 : 72)}
            <span>Offline</span>
          {/if}
          <div>
            {#if onReconnectStorage}
              <button type="button" aria-label="Reconnect" title="Reconnect"
                onclick={() => { void onReconnectStorage?.(); retryMediaAttachment(att.id); }}>
                {#if icons}<Icon name="hard-drive" size={14} />{:else}Reconnect{/if}
              </button>
            {/if}
            <button type="button" aria-label="Retry" title="Retry" onclick={() => retryMediaAttachment(att.id)}>
              {#if icons}<Icon name="refresh" size={14} />{:else}Retry{/if}
            </button>
          </div>
        </div>
      {:else}
        <button type="button" class="target" class:inspecting={!!inspection} class:thumbnail-edge={visual && (att.kind === 'image' || !!att.thumb_url)}
          data-attachment-id={att.id} data-file-id={att.id} data-preview-id={att.kind === 'audio' ? undefined : att.id} data-browse-target
          aria-label={folded ? `Expand stack of ${stack.files.length} images, cover ${att.filename}` : `${visual && !inspection ? 'Preview' : 'Inspect'} ${att.filename}`}
          aria-expanded={folded ? false : undefined}
          title={folded ? `Click to expand · Space to preview · Drag ${att.filename}` : visual && inspection ? 'Double-click or press Space to preview' : undefined}
          tabindex={tile.key === tabStop?.tile.key ? 0 : -1}
          draggable={!inTauri && !att.source_offline}
          onpointerenter={() => inTauri && prewarmDragAttachments([att], { eager: true })}
          onpointerdown={(e) => handlePointerDown(e, tile.item, att)}
          ondragstart={(e) => handleDragStart(e, tile.item, att)}
          onpointermove={(e) => {
            if (!drag && att.kind === 'video' && att.sprite_url && (att.sprite_frames ?? 0) > 1) {
              if (scrubId !== att.id) canvasLeft = canvas.getBoundingClientRect().left;
              scrubId = att.id;
              scrubX = e.clientX;
            }
          }}
          onpointerleave={() => { if (scrubId === att.id) scrubId = null; }}
          onclick={(e) => handleMediaClick(e, att, tile, stack)}>
          {#if visual}
            {#if source && unavailableThumbnails[att.id] !== source}
              <img use:gridImage={{ key: tile.key, id: att.id, url: mediaUrlFor(source, att.id), preview: sharp }} class:svg-mat={isSvgImage(att)}
                alt={att.metadata?.alt_text || att.filename} loading={windowed ? 'eager' : 'lazy'} decoding="async" draggable="false"
                onerror={(e) => {
                  if (thumbnail && e.currentTarget.getAttribute('src') !== mediaUrlFor(thumbnail, att.id)) unavailablePreviews[att.id] = att.preview_url || att.content_url;
                  else if (!storageAvailable && !att.source_offline) markMediaFailed(att.id);
                  else unavailableThumbnails[att.id] = source;
                }}
                class="w-full h-full object-cover" />
            {:else}
              <Icon name={att.kind === 'image' ? 'image' : 'video'} size={18} />
              <span class="filename">{att.filename}</span>
            {/if}
            {#if att.sprite_url && (att.sprite_frames ?? 0) > 1 && scrubId === att.id}
              {@const spriteUrl = resolveAssetUrl(att.sprite_url)}
              {#if !failedSprites[spriteUrl]}
                {@const frames = att.sprite_frames!}
                {@const scrubRatio = Math.max(0, Math.min(1, (scrubX - canvasLeft - cell.x) / cell.width))}
                {@const idx = Math.min(frames - 1, Math.floor(scrubRatio * frames))}
                {@const cover = spriteCover(spriteDims[spriteUrl], frames, idx, cell.width / cell.height)}
                <div class="pointer-events-none absolute inset-0 overflow-hidden">
                  <img src={spriteUrl} alt="" draggable="false" data-scrub-sprite={att.id}
                    use:captureSpriteDims={spriteUrl}
                    onerror={() => { failedSprites = { ...failedSprites, [spriteUrl]: true }; }}
                    class="scrub-sprite absolute left-1/2 top-1/2 max-w-none max-h-none"
                    style:width={cover.widthPct + '%'} style:height={cover.heightPct + '%'}
                    style:opacity={cover.widthPct > 0 ? 1 : 0}
                    style:transform={`translate(-${cover.centerPct}%, -50%)`} />
                </div>
                <div class="scrub-track">
                  <div style:transform={`scaleX(${scrubRatio})`}></div>
                </div>
              {/if}
            {/if}
          {:else}
            {#if cell.height >= 48}
              {#if att.kind === 'audio'}
                <Icon name="music" size={20} />
              {:else}
                <FileTypeIcon filename={att.filename} localPath={att.linked_path} size={short ? 20 : 40} />
              {/if}
            {/if}
            <span class="filename">{att.filename}</span>
            {#if !short}
              <span class="info font-mono-meta">
                {fileExtension(att.filename)} · {formatBytes(att.size_bytes)}
                {#if att.duration_ms} · {formatDuration(att.duration_ms)}{/if}
              </span>
            {/if}
          {/if}
        </button>
      {/if}
      <button type="button" class="check" data-attachment-select={selectedIds.size > 0}
        tabindex={focused === tile.key ? 0 : -1}
        onclick={(e) => e.shiftKey ? onRangeSelectAttachment(att, gridAttachments, covers) : onToggleSelectAttachment(att)}
        aria-pressed={isSel} aria-label={`${isSel ? 'Deselect' : 'Select'} ${folded ? 'cover ' : ''}${att.filename}`}
        title={folded ? 'Select cover only' : 'Select (Cmd/Ctrl+Click, Shift+Click range)'}>
        <Icon name="check" size={12} strokeWidth={2.4} />
      </button>
      {#if att.tags?.length}
        <AttachmentTags item={tile.item} file={att} overlay={att.kind === 'video' ? 'video' : true}
          {activeTag} {onInspectAttachment} {onClickTag} {onRemoveAttachmentTag} />
      {/if}
      {#if att.kind === 'video' && (cell.height >= 50 || cell.width >= 92)}
        {@const duration = att.duration_ms ? formatDuration(att.duration_ms) : ''}
        {@const compact = cell.width < 92}
        {@const showTime = duration && cell.width >= duration.length * 7 + (compact ? 10 : 58)}
        <span class="video-label font-mono-meta" class:compact>
          {#if !compact || !showTime}<Icon name="play" size={10} />{/if}
          {#if showTime}{duration}{/if}
        </span>
      {/if}
      {#if stack}
        {@const size = stack.files.length}
        <div class="stack-tools">
          {#if folded}
            {@const selected = stack.files.filter(file => isSelected(file.id)).length}
            {@const label = `${size} ${stack.exact ? 'identical' : 'similar'}`}
            {#if selected > Number(isSel)}
              <span class="stack-selection" data-stack-selected={selected}>{selected} selected</span>
            {/if}
            <button type="button" class="preview-cover" aria-label={`Preview cover ${att.filename}`} title="Preview cover (Space)"
              onclick={() => openFile(att, tile.item)}>
              <Icon name="zoom-in" size={14} />
            </button>
            <button type="button" class="stack-badge" data-stack-size={size}
              aria-expanded="false" aria-label={`Expand stack of ${label} images`}
              title={`Expand stack of ${label} images`} onclick={() => toggleStack(stack)}>
              <Icon name="layers" size={14} />{size}<span>{stack.exact ? 'identical' : 'similar'}</span><Icon name="chevron-down" size={12} />
            </button>
          {:else}
            <span class="position font-mono-meta">
              {#if tile.copyOf !== undefined}<span>Same as {tile.copyOf + 1} ·</span>{/if}
              {(tile.position ?? 0) + 1} / {size}
            </span>
          {/if}
        </div>
      {/if}
      <div class="metadata font-mono-meta" class:defer={visual && focused !== tile.key}>
        {#if tile.item.channel_slug}
          <button type="button" class="channel" tabindex={focused === tile.key ? 0 : -1}
            onclick={() => onJumpChannel(tile.item.channel_slug!)}>{channelLabel(tile.item.channel_slug)}</button>
        {/if}
        {#if inspection && visual && !folded && !att.source_offline}
          <button type="button" aria-label={`Preview ${att.filename}`} title="Preview (Space)" onclick={() => openFile(att, tile.item)}>
            <Icon name="zoom-in" size={14} />
          </button>
        {:else if visual}
          <span>
            {#if att.width && att.height}<span class="dimensions">{att.width} × {att.height} · </span>{/if}{formatBytes(att.size_bytes)}
          </span>
        {:else}
          <button type="button" title="Download" aria-label={`Download ${att.filename}`}
            onclick={() => onDownloadAttachment(att)}><Icon name="download" size={14} /></button>
        {/if}
      </div>
    </div>
  {:else if tile.kind === 'link'}
    <a
      href={tile.url}
      data-browse-target
      target="_blank"
      rel="noopener noreferrer"
      oncontextmenu={(e) => onItemContextMenu?.(e, tile.item)}
      class="w-full h-full rounded-lg overflow-hidden border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/65 hover:border-[var(--border-strong)] flex flex-col transition-colors"
    >
      {#if tile.imageUrl}
        <div class="h-1/2 bg-[var(--bg-subtle)] overflow-hidden">
          <img src={resolveAssetUrl(tile.imageUrl)} alt={tile.title} loading="lazy" class="w-full h-full object-cover" />
        </div>
      {/if}
      <div class="p-3 flex-1 flex flex-col justify-between gap-2 min-h-0">
        <div
          class="text-xs font-medium text-[var(--ink-primary)] card-clamp min-h-0"
          style:--card-lines={tile.imageUrl ? 3 : Math.max(1, Math.min(4, Math.floor((cell.height - 46) / 16)))}
        >{tile.title}</div>
        <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] flex items-center justify-between gap-1 shrink-0">
          <span class="truncate">{tile.domain}</span>
          {#if tile.item.channel_slug}<span class="shrink-0">{channelLabel(tile.item.channel_slug)}</span>{/if}
        </div>
      </div>
    </a>
  {:else}
    <button
      type="button"
      oncontextmenu={(e) => onItemContextMenu?.(e, tile.item)}
      data-browse-target
      onclick={(e) => { if (!inspectTile(e, tile)) onJumpItem(tile.item); }}
      class="w-full h-full rounded-lg overflow-hidden border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/65 hover:border-[var(--border-strong)] p-3 text-left flex flex-col justify-between gap-2 transition-colors cursor-pointer"
    >
      <div class="text-xs leading-4 overflow-hidden min-h-0 w-full">
        <RichText body={tile.item.body} compact />
      </div>
      <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] shrink-0">{channelLabel(tile.item.channel_slug)}</div>
    </button>
  {/if}
{/snippet}

<style>
  .compact-dump { padding: 6px 8px; }
  .sheet, .surface { display: flex; flex-direction: column; }
  .sheet { min-height: 100%; overflow-anchor: none; user-select: none; }
  .sticky-tools { position: sticky; top: 0; z-index: 4; flex: none; height: var(--toolbar-height); }
  .stack-notice {
    position: absolute;
    top: calc(100% + 4px);
    right: 16px;
    padding: 6px 10px;
    background: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-control);
    color: var(--ink-secondary);
    font-size: 12px;
  }
  .stack-notice button { margin-left: 6px; color: var(--accent); cursor: pointer; }
  .stack-notice button:hover { text-decoration: underline; }
  .surface { flex: auto; padding: 0 24px 16px 16px; overflow: clip; }
  .sheet[data-group-by-date="false"] .surface { padding-top: 12px; padding-right: 16px; }
  .canvas { position: relative; flex: auto; container: stack / inline-size; }
  h2 { display: flex; align-items: center; }
  h2 button, .offline button {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--ink-secondary);
    font-size: 12.5px;
    font-weight: 500;
    border-radius: var(--radius-control);
    padding: 4px 6px;
    margin-left: -4px;
    cursor: pointer;
    scroll-margin-top: var(--toolbar-height);
  }
  h2 button:hover, .offline button:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .count {
    padding: 1px 5px;
    color: var(--ink-muted);
    background: var(--bg-subtle);
    border-radius: 4px;
    font-size: 11px;
    font-weight: 400;
  }
  .cell { position: absolute; border-radius: var(--radius-card); }
  .card-clamp {
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: var(--card-lines, 6);
    line-clamp: var(--card-lines, 6);
    overflow: hidden;
  }
  .cell :global(button), .cell :global(a) { scroll-margin-block: calc(var(--toolbar-height) + 4px) 8px; }
  .cell[data-stack-id]:not(.stacked) :global(button) {
    scroll-margin-top: calc(var(--toolbar-height) + var(--stack-header) + 4px);
  }
  button:focus-visible, .cell :global(a:focus-visible) { outline: 2px solid var(--accent); outline-offset: -2px; }
  .stack-frame {
    position: absolute;
    inset-inline: 0;
    background: var(--bg-subtle);
    border-radius: var(--radius-card);
    pointer-events: none;
  }
  .stack-header {
    position: sticky;
    top: var(--toolbar-height);
    z-index: 2;
    pointer-events: auto;
    height: var(--stack-header);
    background: inherit;
    border-radius: var(--radius-card) var(--radius-card) 0 0;
    display: flex;
    align-items: center;
    gap: 6px;
    padding-inline: 6px;
    font-size: 12px;
    color: var(--ink-secondary);
  }
  .stack-header button {
    display: flex;
    align-items: center;
    gap: 5px;
    height: 26px;
    padding-inline: 6px;
    border-radius: var(--radius-control);
    font-weight: 500;
    cursor: pointer;
    scroll-margin-top: var(--toolbar-height);
  }
  .stack-header button:first-child, .stack-header button:hover { color: var(--ink-primary); }
  .stack-header button:hover { background: var(--bg-hover); }
  .stack-header button:nth-of-type(2) { margin-left: auto; }
  @container stack (width < 420px) { .stack-header > span { display: none; } }
  @container stack (width < 330px) { .stack-header button span { display: none; } }
  .cell.stacked { padding-top: 9px; }
  .stacked::before, .stacked::after {
    content: '';
    position: absolute;
    inset: 0 8% auto;
    height: 12px;
    border-radius: var(--radius-card) var(--radius-card) 0 0;
    background: var(--bg-selected);
    border: 1px solid var(--border-strong);
  }
  .stacked::after { inset: 4px 4% auto; background: var(--bg-hover); }
  .stacked .attachment { z-index: 1; }
  .cell:not(.stacked)::after, .stacked .attachment::after {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: inherit;
    border: 2px solid transparent;
    pointer-events: none;
  }
  .cell.selected:not(.stacked)::after, .stacked.selected .attachment::after { border-color: var(--accent); }
  .check[aria-pressed="false"] :global(svg) { visibility: hidden; }
  .cell[aria-current], .cell:has(.target:focus-visible) { outline: 2px solid var(--accent); outline-offset: 0; }
  .attachment, .target, .offline { width: 100%; height: 100%; border-radius: inherit; overflow: hidden; }
  .attachment { position: relative; background: var(--bg-subtle); container: tile / inline-size; contain: strict; }
  .attachment:not(.visual) { border: 1px solid var(--border-subtle); }
  .target, .offline {
    position: relative;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 6px;
    cursor: pointer;
    color: var(--ink-secondary);
  }
  .visual .target:not(.inspecting) { cursor: zoom-in; }
  .short:not(.visual) .target { gap: 3px; }
  .short:not(.visual) .filename { flex: none; line-height: 16px; }
  .short:not(.visual) .metadata, .short:has(.video-label) .metadata { display: none; }
  .stacked .target { cursor: pointer; }
  .scrub-track {
    position: absolute;
    inset: auto 0 0;
    height: 3px;
    background: var(--accent-fg);
    pointer-events: none;
  }
  .scrub-track div { height: 100%; transform-origin: left center; background: var(--accent); }
  .target > img { position: absolute; inset: 0; }
  .scrub-sprite { object-fit: fill; }
  .sheet[data-layout="justified"] .in-stack .target > img { object-fit: contain; }
  .target .filename { max-width: 92%; font-size: 12px; color: var(--ink-primary); }
  .info { max-width: 96%; font-size: 10.5px; }
  .offline { padding: 8px; text-align: center; font-size: 12px; cursor: default; }
  .offline > span { max-width: 100%; overflow: hidden; overflow-wrap: anywhere; }
  .offline > div { display: flex; flex-wrap: wrap; justify-content: center; gap: 4px; max-width: 100%; flex: none; }
  .offline button { margin: 0; border: 1px solid var(--border-strong); font-size: 11px; }
  .offline.compact { gap: 3px; padding: 3px; }
  .offline.compact button { padding: 3px; }
  .in-stack .offline { padding-bottom: 32px; }
  .offline.compact ~ .metadata { display: none; }
  .check, .metadata, .video-label { position: absolute; display: flex; align-items: center; }
  .check {
    top: 7px;
    left: clamp(0px, 50% - 9px, 7px);
    width: 18px;
    height: 18px;
    justify-content: center;
    border-radius: 5px;
    background: var(--bg-canvas);
    border: 1px solid var(--ink-muted);
    cursor: pointer;
  }
  .visual .check { background: var(--media-control-bg); border-color: var(--media-control-border); }
  .selected .check { background: var(--accent); border-color: var(--accent); color: var(--accent-fg); }
  .metadata, .check { opacity: 0; transition: opacity 100ms; }
  .attachment:is(:hover, :focus-within) :is(.metadata, .check), .surface.has-selection .check { opacity: 1; }
  .selecting .check { opacity: 1; transition: none; }
  @supports (transition-behavior: allow-discrete) {
    .visual .metadata { transition: opacity 100ms, display 100ms allow-discrete; }
    .visual:not(:hover, :focus-within) .metadata.defer { display: none; }
    @starting-style {
      .attachment:is(:hover, :focus-within) .metadata { opacity: 0; }
    }
  }
  .metadata, .video-label {
    font-size: 10.5px;
    pointer-events: none;
    gap: 4px;
    right: 7px;
  }
  .video-label { top: 7px; }
  .video-label.compact {
    inset: auto auto 4px 50%;
    transform: translateX(-50%);
    padding: 2px 3px;
    font-size: 10px;
  }
  @container tile (width < 92px) {
    .visual .metadata { display: none; }
  }
  .metadata { bottom: 7px; left: 7px; justify-content: space-between; color: var(--ink-secondary); }
  .metadata :is(span, button), .target :is(.filename, .info) { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .metadata > span, .metadata button:not(.channel) { margin-left: auto; flex: 0 0 auto; max-width: 100%; }
  .metadata button { cursor: pointer; }
  .attachment:is(:hover, :focus-within) .metadata button { pointer-events: auto; }
  .metadata button:hover { text-decoration: underline; }
  .visual .metadata > *, .video-label {
    padding: 2px 5px;
    border-radius: 4px;
    color: var(--media-badge-ink);
    background: color-mix(in srgb, var(--bg-media) 80%, transparent);
  }
  .stack-tools {
    position: absolute;
    inset: auto 7px 7px;
    display: flex;
    justify-content: flex-end;
    gap: 4px;
    pointer-events: none;
  }
  .stack-tools button, .position, .stack-selection {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 24px;
    padding-inline: 6px;
    border-radius: var(--radius-control);
    color: var(--media-badge-ink);
    background: color-mix(in srgb, var(--bg-media) 82%, transparent);
    font-size: 11px;
    font-weight: 500;
    white-space: nowrap;
  }
  .stack-tools button { cursor: pointer; pointer-events: auto; }
  .stack-tools button:is(:hover, :focus-visible) {
    background: var(--bg-canvas);
    color: var(--ink-primary);
  }
  .stack-selection {
    position: absolute;
    bottom: 28px;
    right: 0;
    background: var(--accent);
    color: var(--accent-fg);
  }
  .stack-badge { margin-left: auto; font-variant-numeric: tabular-nums; }
  .in-stack .metadata { bottom: 36px; }
  .in-stack:has(.stack-selection) .metadata { display: none; }
  @container tile (width < 160px) {
    .stack-tools { inset: auto 4px 4px; gap: 2px; }
    .stack-tools button { padding-inline: 4px; gap: 2px; }
    .stack-badge :global(svg:last-child), .in-stack .metadata { display: none; }
  }
  @container tile (width < 145px) { .position span { display: none; } }
  @container tile (width < 122px) {
    .stack-badge :global(svg:first-child) { display: none; }
    .stack-selection { font-size: 10px; padding-inline: 3px; }
  }
  @container tile (width < 96px) {
    .stack-badge span { display: none; }
    .stack-badge :global(svg:first-child) { display: block; }
  }
  .marquee {
    position: absolute;
    z-index: 2;
    pointer-events: none;
    inset: 0 -24px -16px 0;
    background: var(--marquee-fill);
    clip-path: inset(0 calc(100% - var(--w)) calc(100% - var(--h)) 0 round 2px);
    will-change: transform;
    contain: strict;
  }
  /* Clip the fill and translate the far edges without resizing layout boxes. */
  .marquee::before, .marquee::after {
    content: '';
    position: absolute;
    inset: 0;
    border: solid var(--accent);
    border-width: 1px 0 0 1px;
  }
  .marquee::after {
    border-width: 0 1px 1px 0;
    transform: translate3d(calc(var(--w) - 100%), calc(var(--h) - 100%), 0);
  }
  .selecting, .selecting .target { cursor: crosshair; }
  .selecting .attachment .metadata { opacity: 0; }
  @container tile (width < 216px) { .dimensions { display: none; } }
  @container tile (width < 120px) { .metadata .channel { display: none; } }
  @container feed (width < 460px) {
    .surface { padding-left: 10px; padding-right: 20px; }
  }
  .sheet.quiet .surface { padding: 0; }
  .quiet h2 { padding-inline: 12px; }
</style>
