<script lang="ts">
  import { channelLabel } from '../lib/channels';
  import type { Attachment, Item } from '../lib/types';
  import { matchedAttachments } from '../lib/tags';
  import AttachmentTags from './AttachmentTags.svelte';
  import { fileExtension, formatBytes, formatDateDivider, formatDuration } from '../lib/format';
  import { localYMDFromISO } from '../lib/dateFilter';
  import { getDownloadUrl, resolveAssetUrl } from '../lib/api';
  import { arenaCollections, type ArenaCollection, type OpenArena } from '../lib/arena';
  import ArenaCollectionCard from './ArenaCollectionCard.svelte';
  import {
    beginNativePointerDrag,
    isTauri,
    prewarmDragAttachments,
    setBrowserAttachmentDragData
  } from '../lib/native';
  import FileTypeIcon from './FileTypeIcon.svelte';
  import Icon from './Icon.svelte';

  let {
    items,
    selectedIds = new Set<string>(),
    selectedAttachments = [],
    scrollContainer = null,
    storageAvailable = true,
    storageVolumeLabel = '',
    onReconnectStorage,
    onOpenLightbox,
    onInspectAttachment,
    onOpenTabDump,
    onOpenArena,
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
    selectedIds?: Set<string>;
    selectedAttachments?: Attachment[];
    scrollContainer?: HTMLElement | null;
    storageAvailable?: boolean;
    storageVolumeLabel?: string;
    onReconnectStorage?: () => Promise<void> | void;
    onOpenLightbox: (att: Attachment, item: Item) => void;
    onInspectAttachment?: (att: Attachment, item: Item) => void;
    onOpenTabDump?: (item: Item) => void;
    onOpenArena: OpenArena;
    onJumpChannel: (slug: string) => void;
    activeTag?: string;
    onClickTag: (tag: string) => void;
    onRemoveAttachmentTag: (item: Item, file: Attachment, tag: string) => void;
    onToggleSelectAttachment?: (att: Attachment) => void;
    onRangeSelectAttachment?: (att: Attachment, scopeList: Attachment[]) => void;
    onDownloadAttachment?: (att: Attachment) => void;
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
  const selectionMode = $derived(selectedIds.size > 0);
  let suppressClickAfterDrag = false;
  let scrubId = $state<string | null>(null);
  let scrubRatio = $state(0);
  let spriteDims = $state<Record<string, { w: number; h: number }>>({});
  let gridRootEl: HTMLDivElement | undefined = $state();
  let activeScrollLabel = $state<string | null>(null);
  let scrollPillVisible = $state(false);
  let failedMediaIds = $state<Set<string>>(new Set());
  let mediaRetryNonce = $state<Record<string, number>>({});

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

  function spriteImgStyle(
    dims: { w: number; h: number } | undefined,
    cols: number,
    frameIdx: number
  ): string {
    if (!dims || dims.w <= 0 || dims.h <= 0 || cols <= 0) {
      return 'width: 100%; height: 100%; opacity: 0;';
    }
    const r = dims.w / cols / dims.h;
    if (r >= 1) {
      const tx = ((frameIdx + 0.5) / cols) * 100;
      return `height: 100%; width: ${(cols * r * 100).toFixed(4)}%; left: 50%; top: 0; transform: translateX(-${tx.toFixed(4)}%);`;
    }
    const tx = (frameIdx / cols) * 100;
    return `width: ${(cols * 100).toFixed(4)}%; height: ${((1 / r) * 100).toFixed(4)}%; left: 0; top: 50%; transform: translate(-${tx.toFixed(4)}%, -50%);`;
  }

  function tabDumpMeta(item: Item) {
    const meta = (item.metadata ?? {}) as Record<string, unknown>;
    const totalTabs = typeof meta.total_tabs === 'number' ? meta.total_tabs : 0;
    const unfiledTabs =
      typeof item.reply_count === 'number'
        ? item.reply_count
        : item.reply_thread_id
          ? 0
          : totalTabs;
    const domainsCount = typeof meta.domains_count === 'number' ? meta.domains_count : 0;
    const browser = typeof meta.browser === 'string' ? meta.browser : '';
    const title = item.body?.trim() || `${String(meta.created_label || '')} Tab Dump`.trim();
    const tabLabel =
      totalTabs > 0 && unfiledTabs !== totalTabs
        ? `${unfiledTabs}/${totalTabs} tabs`
        : `${unfiledTabs || totalTabs} ${(unfiledTabs || totalTabs) === 1 ? 'tab' : 'tabs'}`;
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

  const dateGroups = $derived.by(() => {
    const byDay = new Map<string, { key: string; label: string; tiles: GridTile[] }>();
    for (const tile of tiles) {
      const key = localYMDFromISO(tile.item.created_at);
      let group = byDay.get(key);
      if (!group) {
        group = { key, label: formatDateDivider(tile.item.created_at), tiles: [] };
        byDay.set(key, group);
      }
      group.tiles.push(tile);
    }
    return Array.from(byDay.values());
  });

  const gridAttachments = $derived(
    tiles.filter((t): t is Extract<GridTile, { kind: 'attachment' }> => t.kind === 'attachment').map((t) => t.att)
  );

  const dateSections = $derived(
    dateGroups.length ? gridRootEl?.querySelectorAll<HTMLElement>('[data-grid-date-group]') : undefined
  );

  $effect(() => {
    const scroller = scrollContainer;
    if (!scroller) {
      scrollPillVisible = false;
      activeScrollLabel = null;
      return;
    }

    let hideTimer: ReturnType<typeof setTimeout> | null = null;

    const handleScroll = () => {
      const sections = dateSections;
      if (!sections?.length || scroller.scrollTop <= 16) {
        scrollPillVisible = false;
        if (hideTimer) {
          clearTimeout(hideTimer);
          hideTimer = null;
        }
        return;
      }

      const threshold = scroller.getBoundingClientRect().top + 48;
      let lo = 0;
      let hi = sections.length;
      while (lo + 1 < hi) {
        const mid = (lo + hi) >>> 1;
        if (sections[mid].getBoundingClientRect().top <= threshold) lo = mid;
        else hi = mid;
      }
      const label = sections[lo]?.dataset.gridDateLabel;
      if (label) {
        activeScrollLabel = label;
        scrollPillVisible = true;
        if (hideTimer) clearTimeout(hideTimer);
        hideTimer = setTimeout(() => {
          scrollPillVisible = false;
          hideTimer = null;
        }, 900);
      }
    };

    scroller.addEventListener('scroll', handleScroll, { passive: true });
    return () => {
      scroller.removeEventListener('scroll', handleScroll);
      if (hideTimer) clearTimeout(hideTimer);
    };
  });

  function dragTargetsFor(att: Attachment): Attachment[] {
    if (selectedIds.has(att.id) && selectedAttachments.length > 0) {
      return selectedAttachments;
    }
    return [att];
  }

  function handlePointerDown(e: PointerEvent, att: Attachment) {
    if (!inTauri || att.source_offline) return;
    beginNativePointerDrag(e, () => dragTargetsFor(att), {
      onDragStart: () => {
        suppressClickAfterDrag = true;
        setTimeout(() => (suppressClickAfterDrag = false), 220);
      },
      onError: (msg) => onDragError?.(msg)
    });
  }

  function handleMediaClick(e: MouseEvent, att: Attachment, item: Item) {
    if (suppressClickAfterDrag) {
      e.preventDefault();
      return;
    }
    if (e.shiftKey && onRangeSelectAttachment) {
      e.preventDefault();
      onRangeSelectAttachment(att, gridAttachments);
      return;
    }
    if ((e.metaKey || e.ctrlKey) && onToggleSelectAttachment) {
      e.preventDefault();
      onToggleSelectAttachment(att);
      return;
    }
    onOpenLightbox(att, item);
  }
</script>

<div bind:this={gridRootEl} class="relative">
  {#if dateGroups.length > 0 && activeScrollLabel}
    <div
      class={`sticky top-2 z-20 h-0 pointer-events-none flex justify-center items-start transition-opacity duration-200 ${
        scrollPillVisible ? 'opacity-100' : 'opacity-0'
      }`}
      aria-hidden={!scrollPillVisible}
    >
      <span
        data-grid-scroll-date-pill
        class="inline-flex items-center h-6 px-2.5 rounded-full border border-[var(--border-subtle)] bg-[var(--bg-elevated)]/95 text-[11px] font-mono-meta font-medium text-[var(--ink-primary)] whitespace-nowrap"
        style="box-shadow: var(--shadow-toolbar);"
      >
        {activeScrollLabel}
      </span>
    </div>
  {/if}

  <div class="space-y-5">
    {#each dateGroups as grp (grp.key)}
      <section data-grid-date-group={grp.key} data-grid-date-label={grp.label}>
        <div class="flex items-center gap-2 mb-2 px-0.5">
          <h2 class="text-[12px] font-semibold tracking-[-0.01em] text-[var(--ink-secondary)]">
            {grp.label}
          </h2>
          <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] tabular-nums">
            {grp.tiles.length}
          </span>
        </div>

        <div class="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5 gap-2.5">
          {#each grp.tiles as tile (tile.key)}
    {#if tile.kind === 'arena'}
      <div role="group" data-item-id={tile.item.id} data-arena-tile={tile.item.id} oncontextmenu={(e) => onItemContextMenu?.(e, tile.item)}>
        <ArenaCollectionCard item={tile.item} collection={tile.collection} onOpen={onOpenArena} tile />
      </div>
    {:else if tile.kind === 'tab_dump'}
      {@const td = tabDumpMeta(tile.item)}
      <div data-item-id={tile.item.id} class="group aspect-square flex flex-col">
        <div class="mx-3 h-[5px] rounded-t-[5px] border border-b-0 border-[var(--border-subtle)] bg-[var(--bg-subtle)] group-hover:border-[var(--border-strong)] transition shrink-0"></div>
        <button
          type="button"
          data-tab-dump-tile={tile.item.id}
          oncontextmenu={(e) => onItemContextMenu?.(e, tile.item)}
          onclick={() => {
            if (onOpenTabDump) onOpenTabDump(tile.item);
            else if (tile.item.channel_slug) onJumpChannel(tile.item.channel_slug);
          }}
          class="flex-1 min-h-0 w-full rounded-lg border border-[var(--border-subtle)] border-t-2 border-t-[var(--accent)] bg-[var(--bg-elevated)] hover:border-[var(--border-strong)] hover:border-t-[var(--accent)] p-3 flex flex-col justify-between text-left transition cursor-pointer overflow-hidden"
        >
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

          <div class="my-auto py-1 space-y-1.5 min-w-0">
            <div class="text-[13px] font-semibold tracking-[-0.01em] leading-snug text-[var(--ink-primary)] line-clamp-2">
              {td.title}
            </div>
            <div class="font-mono-meta text-[11px] text-[var(--ink-secondary)] tabular-nums">
              {td.tabLabel}{#if td.domainsCount > 0} · {td.domainsCount} {td.domainsCount === 1 ? 'domain' : 'domains'}{/if}
            </div>
          </div>

          <div class="pt-2 border-t border-[var(--border-hairline)] flex items-center justify-between gap-1.5">
            <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">
              {#if tile.item.channel_slug}{channelLabel(tile.item.channel_slug)}{/if}
            </span>
            <span class="inline-flex items-center gap-0.5 text-[11px] font-medium text-[var(--ink-secondary)] group-hover:text-[var(--ink-primary)] shrink-0">
              <span>Open</span>
              <Icon name="arrow-right" size={11} />
            </span>
          </div>
        </button>
      </div>
    {:else if tile.kind === 'attachment'}
      {@const isSel = selectedIds.has(tile.att.id)}
      {#if tile.att.kind === 'image' || tile.att.kind === 'video'}
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div
          data-item-id={tile.item.id} data-attachment-id={tile.att.id}
          draggable={!inTauri && !tile.att.source_offline}
          onpointerenter={() => inTauri && prewarmDragAttachments([tile.att], { eager: true })}
          onpointerdown={(e) => handlePointerDown(e, tile.att)}
          ondragstart={(e) => !inTauri && setBrowserAttachmentDragData(e, dragTargetsFor(tile.att))}
          oncontextmenu={(e) => onAttachmentContextMenu?.(e, tile.att, tile.item)}
          class={`group relative aspect-square rounded-lg overflow-hidden border bg-[var(--bg-subtle)] select-none transition ${
            isSel
              ? 'border-[var(--accent)] ring-2 ring-[var(--accent)]'
              : 'border-[var(--border-subtle)] hover:border-[var(--border-strong)]'
          }`}
        >
          {#if !storageAvailable && failedMediaIds.has(tile.att.id)}
            <div
              data-media-nas-offline={tile.att.id}
              class="w-full h-full p-3 flex flex-col items-center justify-center text-center gap-1.5 bg-[var(--bg-subtle)]"
            >
              <Icon name="hard-drive" size={16} class="text-[var(--ink-muted)]" />
              <div class="text-[11px] leading-snug text-[var(--ink-secondary)]">
                On {storageVolumeLabel || 'external storage'} (unavailable)
              </div>
              <div class="flex items-center gap-1 pt-0.5">
                {#if onReconnectStorage}
                  <button
                    type="button"
                    onclick={(e) => {
                      e.stopPropagation();
                      void onReconnectStorage?.();
                      retryMediaAttachment(tile.att.id);
                    }}
                    class="h-5 px-2 rounded-sm bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[10.5px] font-medium transition cursor-pointer"
                  >
                    Reconnect
                  </button>
                {/if}
                <button
                  type="button"
                  onclick={(e) => {
                    e.stopPropagation();
                    retryMediaAttachment(tile.att.id);
                  }}
                  class="h-5 px-2 rounded-sm border border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[10.5px] font-medium text-[var(--ink-primary)] transition cursor-pointer"
                >
                  Retry
                </button>
              </div>
            </div>
          {:else}
            <button
              type="button"
              onclick={(e) => handleMediaClick(e, tile.att, tile.item)}
              onpointermove={(e) => {
                if (tile.att.kind === 'video' && tile.att.sprite_url && (tile.att.sprite_frames ?? 0) > 1) {
                  const rect = e.currentTarget.getBoundingClientRect();
                  scrubId = tile.att.id;
                  scrubRatio = Math.max(0, Math.min(0.999, (e.clientX - rect.left) / Math.max(1, rect.width)));
                }
              }}
              onpointerleave={() => {
                if (scrubId === tile.att.id) scrubId = null;
              }}
              class="absolute inset-0 w-full h-full block cursor-zoom-in"
            >
              {#if tile.att.kind === 'image'}
                <img
                  src={mediaUrlFor(tile.att.thumb_url || tile.att.content_url, tile.att.id)}
                  alt={tile.att.filename}
                  loading="lazy"
                  draggable="false"
                  onerror={() => {
                    if (!storageAvailable && !tile.att.source_offline) {
                      markMediaFailed(tile.att.id);
                    }
                  }}
                  class="w-full h-full object-cover"
                />
              {:else}
                {#if tile.att.thumb_url}
                  <img
                    src={mediaUrlFor(tile.att.thumb_url, tile.att.id)}
                    alt={tile.att.filename}
                    loading="lazy"
                    draggable="false"
                    onerror={() => {
                      if (!storageAvailable && !tile.att.source_offline) {
                        markMediaFailed(tile.att.id);
                      }
                    }}
                    class="w-full h-full object-cover"
                  />
                {:else}
                  <div class="w-full h-full flex flex-col items-center justify-center text-[var(--ink-muted)] p-3">
                    <Icon name="video" size={22} class="mb-1.5" />
                    <span class="text-[11px] truncate max-w-full">{tile.att.filename}</span>
                  </div>
                {/if}

                {#if tile.att.sprite_url && (tile.att.sprite_frames ?? 0) > 1 && scrubId === tile.att.id}
                  {@const spriteUrl = resolveAssetUrl(tile.att.sprite_url)}
                  {@const frames = tile.att.sprite_frames!}
                  {@const idx = Math.min(frames - 1, Math.floor(scrubRatio * frames))}
                  {@const dims = spriteDims[spriteUrl]}
                  <div class="pointer-events-none absolute inset-0 overflow-hidden">
                    <img
                      src={spriteUrl}
                      alt=""
                      draggable="false"
                      data-scrub-sprite={tile.att.id}
                      use:captureSpriteDims={spriteUrl}
                      class="absolute max-w-none max-h-none pointer-events-none select-none"
                      style={spriteImgStyle(dims, frames, idx)}
                    />
                  </div>
                  <div class="pointer-events-none absolute inset-x-0 bottom-0 h-[3px] bg-black/45">
                    <div
                      class="h-full bg-[var(--accent)]"
                      style={`width: ${Math.round(scrubRatio * 100)}%`}
                    ></div>
                  </div>
                {/if}
              {/if}
            </button>
          {/if}

          {#if onToggleSelectAttachment}
            <button
              type="button"
              onpointerdown={(e) => e.stopPropagation()}
              onclick={(e) => {
                e.stopPropagation();
                if (e.shiftKey && onRangeSelectAttachment) {
                  onRangeSelectAttachment(tile.att, gridAttachments);
                } else {
                  onToggleSelectAttachment(tile.att);
                }
              }}
              class={`absolute top-2 left-2 w-[20px] h-[20px] rounded-[5px] border flex items-center justify-center transition cursor-pointer ${
                isSel
                  ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)] opacity-100'
                  : selectionMode
                    ? 'bg-[var(--media-control-bg)] border-[var(--media-control-border)] opacity-100'
                    : 'bg-[var(--media-control-bg)] border-[var(--media-control-border)] opacity-0 group-hover:opacity-100 focus:opacity-100'
              }`}
              aria-pressed={isSel}
              aria-label={isSel ? `Deselect ${tile.att.filename}` : `Select ${tile.att.filename}`}
              title="Select (⌘/Ctrl+Click, Shift+Click range)"
            >
              {#if isSel}<Icon name="check" size={12} strokeWidth={2.4} />{/if}
            </button>
          {/if}

          <AttachmentTags item={tile.item} file={tile.att} overlay={tile.att.kind === 'video' ? 'video' : true}
            {activeTag} {onInspectAttachment} {onClickTag} {onRemoveAttachmentTag} />
          {#if tile.att.kind === 'video'}
            <div class="pointer-events-none absolute top-2 right-2 font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm bg-black/70 text-white flex items-center gap-1">
              <Icon name="play" size={9} />
              {#if tile.att.duration_ms}<span>{formatDuration(tile.att.duration_ms)}</span>{/if}
            </div>
          {/if}

          <div class="absolute inset-x-0 bottom-0 p-2 bg-gradient-to-t from-black/75 via-black/35 to-transparent opacity-0 group-hover:opacity-100 transition flex items-center justify-between gap-1">
            {#if tile.item.channel_slug}
              <button
                type="button"
                onpointerdown={(e) => e.stopPropagation()}
                onclick={(e) => {
                  e.stopPropagation();
                  onJumpChannel(tile.item.channel_slug!);
                }}
                class="font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm bg-black/55 text-white/90 hover:text-white cursor-pointer"
              >
                {channelLabel(tile.item.channel_slug)}
              </button>
            {/if}
            <span class="font-mono-meta text-[10px] text-white/85">{formatBytes(tile.att.size_bytes)}</span>
          </div>
        </div>
      {:else}
        <!-- Audio or generic file tile -->
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div
          data-item-id={tile.item.id} data-attachment-id={tile.att.id} tabindex="-1"
          onkeydown={e => {
            if (e.key === 'Enter' && e.target === e.currentTarget) onInspectAttachment?.(tile.att, tile.item);
          }}
          draggable={!inTauri && !tile.att.source_offline}
          onpointerenter={() => inTauri && prewarmDragAttachments([tile.att], { eager: true })}
          onpointerdown={(e) => handlePointerDown(e, tile.att)}
          ondragstart={(e) => !inTauri && setBrowserAttachmentDragData(e, dragTargetsFor(tile.att))}
          oncontextmenu={(e) => onAttachmentContextMenu?.(e, tile.att, tile.item)}
          onclick={(e) => {
            if (suppressClickAfterDrag) {
              e.preventDefault();
              return;
            }
            if (e.shiftKey && onRangeSelectAttachment) {
              e.preventDefault();
              onRangeSelectAttachment(tile.att, gridAttachments);
              return;
            }
            if ((e.metaKey || e.ctrlKey) && onToggleSelectAttachment) {
              e.preventDefault();
              onToggleSelectAttachment(tile.att);
              return;
            }
            onInspectAttachment?.(tile.att, tile.item);
          }}
          class={`group relative aspect-square rounded-lg border p-3 flex flex-col justify-between transition select-none cursor-pointer ${
            isSel
              ? 'border-[var(--accent)] ring-2 ring-[var(--accent)] bg-[var(--accent-soft)]'
              : 'border-[var(--border-subtle)] bg-[var(--bg-subtle)] hover:border-[var(--border-strong)]'
          }`}
        >
          <div class="flex items-center justify-between text-[10.5px] font-mono-meta text-[var(--ink-muted)]">
            <div class="flex items-center gap-1.5">
              {#if onToggleSelectAttachment}
                <button
                  type="button"
                  onpointerdown={(e) => e.stopPropagation()}
                  onclick={(e) => {
                    e.stopPropagation();
                    onToggleSelectAttachment(tile.att);
                  }}
                  class={`w-[18px] h-[18px] rounded-[5px] border flex items-center justify-center transition cursor-pointer ${
                    isSel
                      ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)] opacity-100'
                      : selectionMode
                        ? 'border-[var(--ink-muted)] bg-[var(--bg-canvas)] opacity-100'
                        : 'border-[var(--ink-muted)] bg-[var(--bg-canvas)] opacity-0 group-hover:opacity-100 focus:opacity-100'
                  }`}
                  aria-pressed={isSel}
                  aria-label={isSel ? `Deselect ${tile.att.filename}` : `Select ${tile.att.filename}`}
                >
                  {#if isSel}<Icon name="check" size={11} strokeWidth={2.3} />{/if}
                </button>
              {/if}
              <span>{fileExtension(tile.att.filename)}</span>
            </div>
            {#if tile.item.channel_slug}<span>{channelLabel(tile.item.channel_slug)}</span>{/if}
          </div>

          <div class="my-auto flex flex-col items-center text-center px-1">
            {#if tile.att.kind === 'audio'}
              <div class="w-11 h-11 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-secondary)] mb-2">
                <Icon name="music" size={18} />
              </div>
            {:else}
              <div class="mb-2">
                <FileTypeIcon filename={tile.att.filename} localPath={tile.att.linked_path} size={44} />
              </div>
            {/if}
            <div class="text-xs font-medium text-[var(--ink-primary)] line-clamp-2 break-all">{tile.att.filename}</div>
            <AttachmentTags item={tile.item} file={tile.att} {activeTag} {onInspectAttachment} {onClickTag} {onRemoveAttachmentTag} />
          </div>

          <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] flex items-center justify-between">
            <span>{formatBytes(tile.att.size_bytes)}</span>
            <div class="flex items-center gap-1.5">
              {#if tile.att.duration_ms}<span>{formatDuration(tile.att.duration_ms)}</span>{/if}
              {#if onDownloadAttachment}
                <button
                  type="button"
                  onpointerdown={(e) => e.stopPropagation()}
                  onclick={(e) => {
                    e.stopPropagation();
                    onDownloadAttachment(tile.att);
                  }}
                  class="p-1 rounded-sm hover:bg-[var(--bg-hover)] hover:text-[var(--ink-primary)] cursor-pointer"
                  title="Download"
                  aria-label={`Download ${tile.att.filename}`}
                >
                  <Icon name="download" size={12} />
                </button>
              {:else}
                <a
                  href={getDownloadUrl(tile.att.content_url)}
                  download={tile.att.filename}
                  onpointerdown={(e) => e.stopPropagation()}
                  onclick={(e) => e.stopPropagation()}
                  class="p-1 rounded-sm hover:bg-[var(--bg-hover)] hover:text-[var(--ink-primary)]"
                  title="Download"
                  aria-label={`Download ${tile.att.filename}`}
                >
                  <Icon name="download" size={12} />
                </a>
              {/if}
            </div>
          </div>
        </div>
      {/if}
    {:else if tile.kind === 'link'}
      <a
        data-item-id={tile.item.id}
        href={tile.url}
        target="_blank"
        rel="noopener noreferrer"
        oncontextmenu={(e) => onItemContextMenu?.(e, tile.item)}
        class="aspect-square rounded-lg overflow-hidden border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/65 hover:border-[var(--border-strong)] flex flex-col transition"
      >
        {#if tile.imageUrl}
          <div class="h-1/2 bg-[var(--bg-subtle)] overflow-hidden">
            <img src={resolveAssetUrl(tile.imageUrl)} alt={tile.title} loading="lazy" class="w-full h-full object-cover" />
          </div>
        {/if}
        <div class="p-3 flex-1 flex flex-col justify-between min-h-0">
          <div class="text-xs font-medium text-[var(--ink-primary)] line-clamp-3">{tile.title}</div>
          <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] flex items-center justify-between gap-1">
            <span class="truncate">{tile.domain}</span>
            {#if tile.item.channel_slug}<span>{channelLabel(tile.item.channel_slug)}</span>{/if}
          </div>
        </div>
      </a>
    {:else}
      <button
        data-item-id={tile.item.id}
        type="button"
        oncontextmenu={(e) => onItemContextMenu?.(e, tile.item)}
        onclick={() => tile.item.channel_slug && onJumpChannel(tile.item.channel_slug)}
        class="aspect-square rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/65 hover:border-[var(--border-strong)] p-3 text-left flex flex-col justify-between transition cursor-pointer"
      >
        <div class="text-xs text-[var(--ink-primary)] line-clamp-6 whitespace-pre-wrap break-words">{tile.item.body}</div>
        <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)]">{channelLabel(tile.item.channel_slug)}</div>
      </button>
    {/if}
          {/each}
        </div>
      </section>
    {/each}
  </div>
</div>

<style>
  [data-item-id] {
    width: 100%;
    min-width: 0;
    min-height: 0;
    aspect-ratio: 1;
    align-self: start;
  }
</style>
