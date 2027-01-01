<script lang="ts">
  import { shelfBadge, useShelfMembership } from '../lib/shelfMembership.svelte';
  import { isSvgImage, thumbnailSource } from '../lib/imagePreview';
  import { copyFeedback } from '../lib/copyFeedback';
  import { tick } from 'svelte';
  import { articleContent, articlePreview, articleSource, isSocialDomain, paperSummary } from '../lib/article';
  import { ensureLinkMediaCached, refreshLinkEmbed, resolvedLinkEmbed } from '../lib/articleMedia.svelte';
  import ExpiryBadge from './ExpiryBadge.svelte';
  import { channelLabel } from '../lib/channels';
  import { fromOtherDevice, type DeviceIdentity } from '../lib/transfers';
  import TagInput from './TagInput.svelte';
  import AttachmentTags from './AttachmentTags.svelte';
  import { selectAttachmentClick, streamGroups } from '../lib/feed';
  import { isBrowseFocus, isPostClick } from '../lib/inspector';
  import { matchedAttachments } from '../lib/tags';
  import type { Attachment, Item, LinkEmbed } from '../lib/types';
  import { fileExtension, formatBytes, formatDuration, formatTimeExact, formatTimeShort } from '../lib/format';
  import { fileLink, getDownloadUrl, resolveAssetUrl } from '../lib/api';
  import {
    workspaceSelection,
    beginNativePointerDrag,
    isTauri,
    prewarmDragAttachments,
    setBrowserAttachmentDragData
  } from '../lib/native';
  import { beginChannelMovePointerDrag, type DragPreviewPayload, type DragPreviewThumb } from '../lib/dragPreview';
  import { savedRegionFile, pieceLabel, pieceRangeLabel, provenance, quoteBody, type MediaPiece, type Piece } from '../lib/pieces';
  import { itemTitle } from '../lib/quickFind';
  import { recordFiles } from '../lib/usage';
  import { exclusiveVideo } from '../lib/mediaPlayback';
  import { copyAttachments, copyResultToast, copyTextWithFallback } from '../lib/assetActions';
  import { formatMixedReferenceText, referenceCopyToast, resolveCardCopyPlan } from '../lib/cardCopy';
  import { arenaCaption, arenaCollections, blockTitle, collectionLink, inlineArenaFile, isArenaBlock, type OpenArena } from '../lib/arena';
  import ArenaCollectionCard from './ArenaCollectionCard.svelte';
  import AudioPlayer from './AudioPlayer.svelte';
  import { isPDF } from '../lib/filesView';
  import FileTypeIcon from './FileTypeIcon.svelte';
  import { collectionEntries, itemDragFiles, shelfFiles } from '../lib/shelf';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import Icon from './Icon.svelte';
  import EditableMessage from './EditableMessage.svelte';
  import { canEditMessage } from '../lib/editRecent';
  import { useMessageEdits } from '../lib/messageEdits.svelte';
  import RichText from './RichText.svelte';
  import { markdownTags, parseMarkdown } from '../lib/markdown';
  import TagLabel from './TagLabel.svelte';
  import { postActionLabels } from '../lib/actionLabels';
  import MediaToolsPrompt from './MediaToolsPrompt.svelte';
  import { useMediaTools } from '../lib/mediaTools.svelte';
  import { downloadStatusLabel, isDownloadInFlight, type DownloadState } from '../lib/downloads';
  import { getImportMeta } from '../lib/discordImport';

  let {
    item,
    device,
    grouped = false,
    thread = false,
    restoreLoop,
    onProvenance,
    showChannelBadge = false,
    highlighted = false,
    focused = false,
    auditionActive = false,
    auditionNonce = 0,
    auditionToggleNonce = 0,
    selectedIds = new Set<string>(),
    selectedAttachments = [],
    selectedPosts = [],
    themeKey = 'light',
    downloadState = null,
    storageAvailable = true,
    storageVolumeLabel = '',
    onReconnectStorage,
    onFocusItem,
    onInspectItem,
    onInspectAttachment,
    onOpenLightbox,
    onOpenReader,
    onItemUpdated,
    onExpandEmbed,
    onOpenArena,
    onOpenThread,
    onJumpChannel,
    activeTag,
    onClickTag,
    onTogglePin,
    onKeep,
    onAddTag,
    onRemoveTag,
    onRemoveAttachmentTag,
    onRetryMedia,
    onToggleSelectAttachment,
    onRangeSelectAttachment,
    onDownloadAttachment,
    onMoveItem,
    onItemContextMenu,
    onAttachmentContextMenu,
    onDragError
  }: {
    item: Item;
    device: DeviceIdentity;
    grouped?: boolean;
    thread?: boolean;
    restoreLoop?: Extract<MediaPiece, { derived_kind: 'audio_loop' }> | null;
    onProvenance: (piece: Piece) => void;
    showChannelBadge?: boolean;
    highlighted?: boolean;
    focused?: boolean;
    auditionActive?: boolean;
    auditionNonce?: number;
    auditionToggleNonce?: number;
    selectedIds?: Set<string>;
    selectedAttachments?: Attachment[];
    selectedPosts?: Item[];
    themeKey?: string;
    downloadState?: DownloadState | null;
    storageAvailable?: boolean;
    storageVolumeLabel?: string;
    onReconnectStorage?: () => Promise<void> | void;
    onFocusItem?: (item: Item) => void;
    onInspectItem?: (item: Item) => void;
    onInspectAttachment?: (att: Attachment, item: Item) => void;
    onOpenLightbox: (att: Attachment, item: Item) => void;
    onOpenReader?: (link: LinkEmbed) => void;
    onItemUpdated?: (item: Item) => void;
    onExpandEmbed?: () => void;
    onOpenArena?: OpenArena;
    onOpenThread: (item: Item) => void;
    onJumpChannel: (slug: string) => void;
    activeTag?: string;
    onClickTag: (tag: string) => void;
    onTogglePin: (item: Item) => void;
    onKeep: (item: Item) => void;
    onAddTag: (item: Item, tags: string[]) => void;
    onRemoveTag: (item: Item, tag: string) => void;
    onRemoveAttachmentTag: (item: Item, file: Attachment, tag: string) => void;
    onRetryMedia?: (item: Item) => void;
    onToggleSelectAttachment?: (att: Attachment) => void;
    onRangeSelectAttachment?: (att: Attachment, scopeList: Attachment[]) => void;
    onDownloadAttachment?: (att: Attachment) => void;
    onMoveItem?: (itemId: string, targetChannelSlug: string) => void | Promise<void>;
    onItemContextMenu?: (e: MouseEvent, item: Item, triggerEditTags?: () => void) => void;
    onAttachmentContextMenu?: (e: MouseEvent, att: Attachment, item: Item, triggerEditTags?: () => void) => void;
    onDragError?: (msg: string) => void;
  } = $props();

  const edits = useMessageEdits();
  const surface = $derived(thread ? 'thread' : 'stream');
  const editing = $derived(edits.editing(item.id, surface));
  const source = $derived(provenance(item));
  const importMeta = $derived(getImportMeta(item));
  const references = $derived(item.refs?.filter(ref => ref.relation !== 'copy' && ref.target) ?? []);
  const savedRegion = $derived(savedRegionFile(item));
  const collection = $derived(collectionEntries(item));
  const selectedFiles = $derived(selectedAttachments.filter((att) => att.item_id === item.id));
  const onShelf = useShelfMembership();
  let showActionIcons = $state(false);
  let hovering = $state(false);
  let actionsFocused = $state(false);

  function placeGroupedActions(actions: HTMLElement) {
    if (matchMedia('(hover: none), (width < 48rem)').matches) return;
    const card = actions.closest('article');
    const feed = card?.closest('[data-wzyrm-part="feed"]');
    if (!card || !feed) return;
    const place = () => {
      const box = card.getBoundingClientRect();
      const viewport = feed.getBoundingClientRect();
      const above = 4 - actions.offsetHeight;
      if (box.top + above >= viewport.top || box.bottom <= viewport.top) {
        actions.style.removeProperty('--group-actions-top');
        return;
      }
      const caption = card.querySelector('[data-message-body]')?.getBoundingClientRect();
      const bar = actions.getBoundingClientRect();
      let top = Math.max(viewport.top, caption?.bottom ?? box.top);
      for (const pick of card.querySelectorAll('.photo > button[aria-pressed]')) {
        const rect = pick.getBoundingClientRect();
        if (rect.top >= top + bar.height) break;
        if (rect.bottom > top && rect.right > bar.left && rect.left < bar.right) top = rect.bottom + 4;
      }
      actions.style.setProperty('--group-actions-top', Math.ceil(Math.min(top, viewport.bottom - bar.height) - box.top) + 'px');
    };
    place();
    const resize = new ResizeObserver(place);
    resize.observe(card);
    feed.addEventListener('scroll', place);
    window.addEventListener('resize', place);
    return () => {
      resize.disconnect();
      feed.removeEventListener('scroll', place);
      window.removeEventListener('resize', place);
      actions.style.removeProperty('--group-actions-top');
    };
  }
  let addingTag = $state(false);
  let tagDraft = $state('');
  let tagInput: TagInput | undefined = $state();
  let expandedEmbedIds = $state<Set<string>>(new Set());
  let refreshingEmbedIds = $state<Set<string>>(new Set());
  let refreshedEmbedIds = $state<Set<string>>(new Set());
  let brokenEmbedImgs = $state<Set<string>>(new Set());
  const refreshTimers = new Map<string, ReturnType<typeof setTimeout>>();

  $effect(() => () => {
    for (const t of refreshTimers.values()) clearTimeout(t);
    refreshTimers.clear();
  });
  let failedMediaIds = $state<Set<string>>(new Set());
  let failedThumbs = $state<Record<string, string>>({});
  let mediaRetryNonce = $state<Record<string, number>>({});
  let draggingMove = $state(false);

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

  const inTauri = isTauri();
  const tools = useMediaTools();
  let regionPrompt = $state<ReturnType<typeof MediaToolsPrompt>>();
  const selectionMode = $derived(selectedIds.size > 0);

  const arena = $derived(onOpenArena ? arenaCollections(item) : []);
  const arenaFile = $derived(inlineArenaFile(item));
  const caption = $derived.by(() => {
    const text = arenaCaption(item, arena);
    return item.links?.some(link => link.url === text?.trim() && hasPreview(link)) ? '' : text;
  });
  const fileSource = $derived(item.attachments?.length && item.links?.length === 1 && item.links[0].url === caption?.trim()
    ? item.links[0] : null);
  const originalQuote = $derived(source?.derived_kind === 'article_quote' && item.body === quoteBody(source) ? source : null);
  const blocks = $derived(caption && !fileSource && !originalQuote ? parseMarkdown(caption) : []);
  const visibleTags = $derived.by(() => {
    const tags = item.tags ?? [];
    if (addingTag || !tags.length || originalQuote) return tags;
    const inline = markdownTags(blocks);
    return tags.filter((tag) => !inline.has(tag.name.toLowerCase()));
  });
  const links = $derived(arena.length ? item.links?.filter((link) => !collectionLink(link.url, arena)) : item.links);
  const replies = $derived((item.reply_count ?? 0) - arena.reduce((n, c) => n + (c.remaining_blocks ?? c.archived_blocks), 0));
  const showReplies = $derived(replies > 0);
  const arenaDownload = $derived(downloadState?.platformLabel === 'Are.na');
  const allAttachments = $derived(item.attachments ?? []);
  const matching = $derived(matchedAttachments(item));
  const subset = $derived(matching.length > 0 && matching.length < allAttachments.length);
  let showAll = $state(false);
  const visible = $derived(showAll && subset ? allAttachments : matching);
  const images = $derived(visible.filter((a) => a.kind === 'image'));
  const videos = $derived(visible.filter((a) => a.kind === 'video'));
  const firstAudio = $derived(visible.find(a => a.kind === 'audio'));
  const longGallery = $derived(!subset && visible.length > 12 && !!visible[0]?.metadata?.source_link_id &&
    visible.every(a => (a.kind === 'image' || a.kind === 'video') && a.metadata?.source_link_id === visible[0].metadata?.source_link_id));
  let galleryExpanded = $state(false);
  const groups = $derived(streamGroups(longGallery && !galleryExpanded ? visible.slice(0, 9) : visible));
  const hasVisualAttachments = $derived(images.length > 0 || videos.length > 0);

  // The keyed tile keeps its first box even when a later item.updated supplies dimensions.
  function reservePreview(node: HTMLElement, initial: Attachment | null) {
    function update(file: Attachment | null) {
      if (!file) {
        node.style.aspectRatio = node.style.width = '';
      } else if (!node.style.aspectRatio) {
        const video = file.kind === 'video';
        const ratio = file.width && file.height && file.width > 0 && file.height > 0
          ? file.width / file.height : video ? 16 / 9 : 4 / 3;
        node.style.aspectRatio = String(ratio);
        if (!video) node.style.width = `${Math.max(96, Math.min(file.width || 440, 440, 380 * ratio))}px`;
      }
    }
    update(initial);
    return { update };
  }

  function imageGridClass(n: number) {
    if (n === 1) return 'grid-cols-1 max-w-[440px]';
    if (n === 2) return 'grid-cols-2 max-w-[540px]';
    if (n === 3) return 'grid-cols-2 grid-rows-2 h-[280px] sm:h-[310px] max-w-[540px]';
    if (n === 4) return 'grid-cols-2 max-w-[520px]';
    return 'grid-cols-3 max-w-[560px]';
  }

  function hasPreview(link: LinkEmbed) {
    return link.title || link.description?.trim() || articleSource(link) ||
      (!hasVisualAttachments && link.image_url && !brokenEmbedImgs.has(link.id));
  }

  async function toggleEmbed(e: MouseEvent, id: string) {
    const card = (e.currentTarget as HTMLElement).closest<HTMLElement>('[data-link-embed]');
    const next = new Set(expandedEmbedIds);
    const opening = !next.delete(id);
    if (opening) {
      onExpandEmbed?.();
      next.add(id);
      const target = links?.find((entry) => entry.id === id);
      if (target) ensureLinkMediaCached(resolvedLinkEmbed(target), (updated) => onItemUpdated?.(updated));
    }
    expandedEmbedIds = next;
    await tick();
    card?.scrollIntoView({ block: 'nearest', inline: 'nearest', behavior: 'instant' });
  }

  async function refreshInlineEmbed(lk: LinkEmbed) {
    if (refreshingEmbedIds.has(lk.id)) return;
    const next = new Set(refreshingEmbedIds);
    next.add(lk.id);
    refreshingEmbedIds = next;
    try {
      const res = await refreshLinkEmbed(lk, (updated) => onItemUpdated?.(updated));
      if (res?.link) {
        const doneSet = new Set(refreshedEmbedIds);
        doneSet.add(lk.id);
        refreshedEmbedIds = doneSet;
        const prevTimer = refreshTimers.get(lk.id);
        if (prevTimer) clearTimeout(prevTimer);
        refreshTimers.set(
          lk.id,
          setTimeout(() => {
            refreshTimers.delete(lk.id);
            const cleared = new Set(refreshedEmbedIds);
            cleared.delete(lk.id);
            refreshedEmbedIds = cleared;
          }, 2200)
        );
      }
    } catch (err) {
      onDragError?.(err instanceof Error && err.message ? err.message : 'Could not refresh archived copy.');
    } finally {
      const done = new Set(refreshingEmbedIds);
      done.delete(lk.id);
      refreshingEmbedIds = done;
    }
  }

  async function copyEmbedText(e: MouseEvent, text: string) {
    const done = copyFeedback(e);
    if (!await copyTextWithFallback(text, item.id)) return onDragError?.('Copy failed');
    done();
  }

  function handleMoveItemPointerDown(e: PointerEvent) {
    if (item._queued || !onMoveItem || e.button !== 0 || e.pointerType === 'touch') return;
    const firstAtt = allAttachments[0];
    const firstLink = item.links?.[0];
    const title =
      allAttachments.length > 1
        ? `${allAttachments.length} attachments`
        : firstLink?.title ||
          firstAtt?.filename ||
          item.body.trim().split('\n')[0]?.slice(0, 60) ||
          'Move item';

    const thumbs: DragPreviewThumb[] = allAttachments.slice(0, 3).map((a) => ({
      url:
        a.kind === 'image'
          ? resolveAssetUrl(thumbnailSource(a))
          : a.kind === 'video' && a.thumb_url
            ? resolveAssetUrl(a.thumb_url)
            : null,
      icon: a.kind === 'audio' ? 'music' : a.kind === 'video' ? 'video' : a.kind === 'image' ? 'image' : 'file-text',
      isVideo: a.kind === 'video'
    }));

    if (thumbs.length === 0 && firstLink?.image_url) {
      thumbs.push({ url: resolveAssetUrl(firstLink.image_url), icon: 'link' });
    }

    const post = item;
    const move = (_ids: string[], slug: string) => onMoveItem?.(post.id, slug);
    const drag = {
      preview: {
        kind: 'item',
        title,
        subtitle: 'Drag to a thread or channel',
        thumbUrl: thumbs[0]?.url ?? null,
        thumbs,
        icon: firstLink ? 'link' : firstAtt?.kind === 'audio' ? 'music' : firstAtt?.kind === 'video' ? 'video' : firstAtt ? 'file-text' : 'grip',
        count: allAttachments.length > 1 ? allAttachments.length : 1
      } satisfies DragPreviewPayload,
      onDragStart: () => {
        showActionIcons = true;
        draggingMove = true;
      },
      onDragEnd: () => {
        draggingMove = false;
      }
    };
    if (inTauri) {
      e.stopPropagation();
      beginNativePointerDrag(e, () => itemDragFiles(post), {
        ...drag, onError: onDragError,
        workspace: {
          kind: 'posts', entries: [{ item_id: post.id }], channelSlug: post.channel_slug,
          threadId: post.thread_id, onMove: move
        }
      });
    } else {
      beginChannelMovePointerDrag(e, {
        ...drag, itemIds: [post.id], sourceChannelSlug: post.channel_slug, threadId: post.thread_id, onDropChannel: move
      });
    }
  }

  function closeTagEditor() {
    addingTag = false;
    tagDraft = '';
  }

  function openTagEditor() {
    addingTag = true;
    tagInput?.focus();
  }

  const copyPlan = $derived(
    resolveCardCopyPlan({
      item,
      selectedFiles,
      visible,
      savedRegion,
      collection,
      references,
      source,
      desktop: inTauri
    })
  );

  async function copyContent(event: MouseEvent) {
    if (!copyPlan.available) return;
    const done = copyFeedback(event);
    try {
      let feedbackLabel: string | undefined;
      let notice: string | null = null;
      if (copyPlan.kind === 'selected') {
        notice = copyResultToast(await copyAttachments(copyPlan.files));
        feedbackLabel = notice ?? undefined;
      } else if (copyPlan.kind === 'text') {
        if (!await copyTextWithFallback(copyPlan.text, item.id)) return onDragError?.('Copy failed');
      } else if (copyPlan.kind === 'file') {
        if (copyPlan.isSavedRegion && tools.missing) return regionPrompt?.show();
        notice = copyResultToast(await copyAttachments([copyPlan.file]));
        feedbackLabel = notice ?? undefined;
      } else if (copyPlan.kind === 'reference-files') {
        if (inTauri && copyPlan.hasRegion && tools.missing) {
          return onDragError?.('Enable Media Tools to copy this clip.');
        }
        const result = await copyAttachments(copyPlan.files);
        notice = referenceCopyToast(result);
        feedbackLabel = notice ?? result;
      } else if (copyPlan.kind === 'reference-text') {
        if (!await copyTextWithFallback(copyPlan.text, item.id)) return onDragError?.('Copy failed');
        if (copyPlan.allUrls) {
          notice = copyPlan.count > 1 ? 'Reference links copied' : 'Reference link copied';
          feedbackLabel = notice;
        }
      } else if (copyPlan.kind === 'reference-mixed') {
        if (inTauri) {
          if (copyPlan.hasRegion && tools.missing) {
            return onDragError?.('Enable Media Tools to copy this clip.');
          }
          const desktopFiles = collection.length
            ? shelfFiles(collection).filter((file) => !file.source_offline)
            : copyPlan.units.flatMap((unit) => (unit.kind === 'file' ? [unit.file] : []));
          if (desktopFiles.length) {
            const result = await copyAttachments(desktopFiles);
            notice = referenceCopyToast(result);
            feedbackLabel = notice ?? result;
          } else {
            const payload = formatMixedReferenceText(copyPlan.units, fileLink);
            if (!await copyTextWithFallback(payload, item.id)) return onDragError?.('Copy failed');
            notice = 'Reference content copied';
            feedbackLabel = notice;
          }
        } else {
          const payload = formatMixedReferenceText(copyPlan.units, fileLink);
          if (!await copyTextWithFallback(payload, item.id)) return onDragError?.('Copy failed');
          notice = 'Reference content copied';
          feedbackLabel = notice;
        }
      }
      done(feedbackLabel);
      if (notice) onDragError?.(notice);
    } catch (err) {
      onDragError?.(err instanceof Error && err.message ? err.message : 'Copy failed');
    }
  }

  function handleAttachmentPointerDown(e: PointerEvent, pick: Attachment | Item, owner = item) {
    if (!inTauri || owner._queued || ('source_offline' in pick && pick.source_offline)) return;
    const { files, workspace } = workspaceSelection(pick, selectedAttachments, selectedPosts, owner.thread_id);
    beginNativePointerDrag(e, () => files, { workspace, onError: onDragError });
  }

  function handleAttachmentDragStart(e: DragEvent, pick: Attachment | Item, owner = item) {
    if (inTauri || owner._queued) return e.preventDefault();
    const { files, workspace } = workspaceSelection(pick, selectedAttachments, selectedPosts, owner.thread_id);
    setBrowserAttachmentDragData(e, files, workspace);
  }

  const selectionScope = $derived(groups.flatMap(group => group.files));

  function selectAttachment(e: MouseEvent, file: Attachment, checkbox = false) {
    return selectAttachmentClick(e, file, selectionScope, onToggleSelectAttachment, onRangeSelectAttachment, checkbox);
  }

</script>

{#snippet tagsFor(file: Attachment, overlay: boolean)}
  <AttachmentTags {item} {file} {overlay} {activeTag} {onInspectAttachment} {onClickTag} {onRemoveAttachmentTag} />
{/snippet}

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<article
  {@attach onShelf(item.id) ? shelfBadge({ stream: true }) : undefined}
  data-wzyrm-part="card"
  data-item-id={item.id}
  tabindex="-1"
  data-grouped={grouped || undefined}
  class:continuation={grouped && !allAttachments.length && !links?.length && !source && blocks[0]?.kind === 'paragraph'}
  onpointerdown={(e) => {
    if (!(e.target instanceof Element) || e.target.closest('button, a, input, [role="button"]')) return;
    if (e.target === e.currentTarget || e.target.closest('[data-capture-meta]')) handleMoveItemPointerDown(e);
  }}
  data-keep-mounted={editing || addingTag || showAll || expandedEmbedIds.size > 0 || draggingMove || undefined}
  onpointerenter={() => { showActionIcons = true; hovering = true; }}
  onpointerleave={() => (hovering = false)}
  onfocusin={(e) => {
    showActionIcons = true;
    if (isBrowseFocus(e)) onFocusItem?.(item);
  }}
  onclick={(e) => { if (isPostClick(e)) onFocusItem?.(item); }}
  oncontextmenu={(e) => {
    if (e.target instanceof Element && e.target.closest('[data-message-editor]')) return;
    if (!item._queued) onItemContextMenu?.(e, item, openTagEditor);
  }}
  class={`group relative rounded-lg px-3 ${grouped ? 'py-1' : 'py-2'} transition-colors ${
    highlighted ? 'item-jump-highlight' : ''
  } ${
    focused && !editing ? 'ring-1 ring-[var(--accent-border)] focus-visible:ring-0 bg-[var(--bg-hover)]/45' : ''
  } ${
    item._queued
      ? 'bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/30'
      : item.pinned
        ? "hover:bg-[var(--bg-hover)]/50 before:content-[''] before:absolute before:left-0 before:top-2 before:bottom-2 before:w-[2px] before:rounded-full before:bg-[var(--accent)]"
        : editing ? '' : 'hover:bg-[var(--bg-hover)]/45'
  }`}
>
  {#if !grouped}
    <div data-capture-meta class="@container/meta flex items-center min-w-0 whitespace-nowrap gap-1.5 text-[11px] mb-1">
      {#if item.author_kind !== 'user'}
        {#if importMeta}
          <span title={item.author_name || item.author_kind} class="inline-flex items-center min-w-0 gap-1 text-[var(--ink-secondary)] font-medium text-[11.5px]">
            <span class="truncate">{item.author_name || item.author_kind}</span>
            <span class="px-1 py-px rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[var(--ink-muted)] font-mono-meta text-[9.5px] uppercase tracking-[0.02em] shrink-0">bot</span>
          </span>
        {:else}
          <span title={item.author_name || item.author_kind} class="inline-flex items-center min-w-0 gap-1 px-1.5 py-0.5 rounded-sm bg-[var(--accent-soft)] text-[var(--accent)] font-medium font-mono-meta text-[10.5px]">
            <Icon name="cpu" size={11} />
            <span class="truncate">{item.author_name || item.author_kind}</span>
          </span>
        {/if}
      {:else if importMeta && item.author_name}
        <span
          class="truncate text-[11.5px] font-medium text-[var(--ink-secondary)]"
          title={importMeta.author_username ? `${item.author_name} (@${importMeta.author_username})` : item.author_name}
        >
          {item.author_name}
        </span>
      {/if}

      {#if showChannelBadge && item.channel_slug}
        <button
          type="button"
          onclick={() => onJumpChannel(item.channel_slug!)}
          title={channelLabel(item.channel_slug)}
          class="font-mono-meta truncate px-1.5 py-0.5 rounded-sm bg-[var(--bg-subtle)] hover:bg-[var(--bg-selected)] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer"
        >
          {channelLabel(item.channel_slug)}
        </button>
      {/if}

      <time class="font-mono-meta text-[var(--ink-muted)]" datetime={item.created_at} title={formatTimeExact(item.created_at)}>
        {formatTimeShort(item.created_at)}
      </time>

      {#if fromOtherDevice(item.source_device, item.actor_id, device)}
        <span class="font-mono-meta truncate text-[11px] text-[var(--ink-muted)]">· {item.source_device?.toLowerCase()}</span>
      {/if}

      {#if item.expires_at && !item.pinned}
        <ExpiryBadge {item} {onKeep} />
      {/if}
      {#if item._queued}
        <span
          class={`text-[10.5px] font-mono-meta px-1.5 py-0.5 rounded-sm ${
            item._queueState === 'needs_attention'
              ? 'text-[var(--status-danger)] bg-[var(--status-danger-soft)]'
              : 'text-[var(--status-warn)] bg-[var(--status-warn-soft)]'
          }`}
          title={item._queueError || undefined}
        >
          {item._queueState === 'auth_required'
            ? 'sign in to sync'
            : item._queueState === 'needs_attention'
              ? 'needs attention'
              : 'Waiting to sync'}
        </span>
      {/if}
    </div>

  {/if}
  {#if !item._queued && !editing}
    <div class="card-actions" class:dragging={draggingMove}
      {@attach grouped && (hovering || actionsFocused) ? placeGroupedActions : undefined}
      onfocusin={() => (actionsFocused = true)}
      onfocusout={() => (actionsFocused = false)}>
      {#if grouped}
        <time class="font-mono-meta text-[11px] text-[var(--ink-muted)] px-1.5"
          datetime={item.created_at} title={formatTimeExact(item.created_at)}>{formatTimeShort(item.created_at)}</time>
      {/if}
      <button type="button" onclick={copyContent}
        disabled={!copyPlan.available}
        data-tip={copyPlan.available ? '' : undefined}
        title={copyPlan.available ? undefined : copyPlan.reason}
        aria-label={copyPlan.label}>
        {#if showActionIcons}<Icon name="copy" size={14} />{/if}
      </button>
      {#if canEditMessage(item)}
        <button type="button" data-edit-message onclick={() => { onExpandEmbed?.(); edits.start(item.id, surface); }}
          data-tip data-shortcut="E" aria-label="Edit message">
          {#if showActionIcons}<Icon name="pencil" size={14} />{/if}
        </button>
      {/if}
      <button type="button" onclick={() => onTogglePin(item)} aria-pressed={item.pinned}
        data-tip aria-label={postActionLabels(item.attachments?.length ?? 0, item.pinned).pin}>
        {#if showActionIcons}<Icon name={item.pinned ? 'pin-filled' : 'pin'} size={14} />{/if}
      </button>
      {#if allAttachments.length > 1}
        <button type="button" onclick={openTagEditor} data-tip aria-label="Tag entire post">
          {#if showActionIcons}<Icon name="tag" size={14} />{/if}
        </button>
      {/if}
      <button type="button" aria-haspopup="menu" aria-label="More" data-tip
        onclick={(e) => onItemContextMenu?.(e, item, openTagEditor)}>
        <Icon name="more" size={14} />
      </button>
      {#if onMoveItem}
        <button type="button" data-move-item-grip={item.id} onpointerdown={handleMoveItemPointerDown}
          onclick={(e) => e.stopPropagation()} data-tip aria-label="Drag post to a thread, channel or Shelf">
          {#if showActionIcons || draggingMove}<Icon name="grip" size={14} />{/if}
        </button>
      {/if}
    </div>
  {/if}

  {#if source}
    <div class="flex items-center gap-2 min-w-0 mb-1" data-wzyrm-part="provenance">
      <button type="button" onclick={() => source && onProvenance(source)}
        class="inline-flex items-center min-w-0 gap-1.5 px-1.5 py-1 rounded-md text-xs text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] bg-[var(--bg-subtle)] hover:bg-[var(--bg-selected)] cursor-pointer"
        title={`From ${pieceLabel(source)}`} aria-label={`From ${pieceLabel(source)}`}>
        <Icon name="reply" size={13} />
        {#if source.derived_kind === 'audio_loop' || source.derived_kind === 'video_clip'}
          <span class="min-w-0 flex flex-col sm:flex-row sm:gap-1 text-left">
            <span class="truncate">From {source.source_filename}</span>
            <span class="shrink-0 whitespace-nowrap tabular-nums"><span class="hidden sm:inline">· </span>{pieceRangeLabel(source)}</span>
          </span>
        {:else}
          <span class="truncate">From {pieceLabel(source)}</span>
        {/if}
      </button>
      {#if savedRegion && !savedRegion.source_offline}
        {@const file = savedRegion}
        <button type="button" draggable={!inTauri && !tools.missing}
          onpointerdown={(e) => tools.missing ? regionPrompt?.show() : handleAttachmentPointerDown(e, item)}
          ondragstart={(e) => !tools.missing && handleAttachmentDragStart(e, item)}
          onclick={() => tools.missing ? regionPrompt?.show() : onDownloadAttachment?.(file)}
          title="Download"
          class="inline-flex shrink-0 items-center gap-1 text-xs text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] cursor-grab">
          <Icon name="grip" size={13} />{file.kind === 'video' ? 'Drag Clip' : 'Drag Slice'}
        </button>
      {/if}
    </div>
  {/if}

  {#if importMeta?.reply_to}
    <div class="flex items-center gap-1.5 min-w-0 mb-1 text-[11.5px] text-[var(--ink-muted)]">
      <Icon name="reply" size={12} class="shrink-0" />
      <span class="shrink-0 font-medium text-[var(--ink-secondary)]">
        Replying to {importMeta.reply_to.author_name || 'a message'}
      </span>
      {#if importMeta.reply_to.excerpt}
        <span class="truncate">{importMeta.reply_to.excerpt}</span>
      {/if}
    </div>
  {/if}

  {#if savedRegion}<MediaToolsPrompt bind:this={regionPrompt} />{/if}
  <EditableMessage {item} {surface}>
    {#if originalQuote}
      <blockquote class="border-l-2 border-[var(--border-strong)] pl-3 text-[13.5px] whitespace-pre-wrap break-words">{originalQuote.quote}</blockquote>
      {#if /^https?:\/\//i.test(originalQuote.source_url)}
        <a class="block text-xs mt-1 pl-3 text-[var(--accent)] truncate hover:underline" href={originalQuote.source_url} target="_blank" rel="noopener noreferrer">{originalQuote.source_title || originalQuote.source_url}</a>
      {/if}
    {:else if fileSource}
      <a class="inline-flex max-w-full items-center gap-1.5 align-middle text-xs text-[var(--ink-secondary)] hover:text-[var(--accent)] hover:underline"
        href={fileSource.url} title={fileSource.url} target="_blank" rel="noopener noreferrer">
        <Icon name="link" size={13} />
        <span class="truncate">{fileSource.domain || fileSource.url}</span>
        <Icon name="external-link" size={11} />
      </a>
    {:else if caption}
      <RichText body={blocks} itemId={item.id} {onClickTag} {onJumpChannel} />
    {/if}
  </EditableMessage>

  {#if onOpenArena && arena.length}
    <div class="mt-1 space-y-2">
      {#each arena as collection (collection.slug)}
        <ArenaCollectionCard {item} {collection} onOpen={onOpenArena} onRetry={onRetryMedia} />
      {/each}
    </div>
  {/if}

  {#if source?.derived_kind !== 'article_quote' && links && links.length > 0}
    <div class="mt-2 space-y-2">
      {#each links as rawLink (rawLink.id)}
        {@const lk = resolvedLinkEmbed(rawLink)}
        {#if hasPreview(lk)}
          {@const sourceText = articleSource(lk)}
          {@const paper = paperSummary(lk)}
          {@const preview = paper?.abstract ?? articlePreview(lk)}
          {@const full = sourceText || preview}
          {@const showThumb = !paper && !hasVisualAttachments && lk.image_url && !brokenEmbedImgs.has(lk.id)}
          {@const expanded = !!full && expandedEmbedIds.has(lk.id)}
          {@const content = expanded ? articleContent(lk) : null}
          {@const social = isSocialDomain(lk.domain)}
          {@const showReader = sourceText && onOpenReader && (isArenaBlock(lk.url) || !social || sourceText.length > 900)}
          {@const expandable = full.length > (lk.description?.trim().length ?? 0) + 12 || full.length > 150 || full.includes('\n')}
          <div
            data-link-embed={lk.id}
            data-embed-expanded={expanded}
            class={arenaFile ? 'max-w-[580px]' : `link-card ${expanded ? 'expanded' : hasVisualAttachments ? 'max-w-[580px]' : 'max-w-[620px]'}`}
          >
            <div class={`flex ${expanded ? 'items-center' : 'flex-col sm:flex-row'}`}>
              <div class={`flex-1 min-w-0 flex flex-col justify-center gap-1 ${arenaFile ? '' : expanded ? 'embed-header' : 'px-3 py-2.5'}`}>
                {#if arenaFile}
                  <div class="flex items-center gap-2 text-[12px] text-[var(--ink-secondary)]">
                    <a class="inline-flex items-center gap-1.5 min-w-0 hover:underline" href={lk.url}
                      title={lk.title || lk.url} target="_blank" rel="noopener noreferrer" onclick={(e) => e.stopPropagation()}>
                      <Icon name="arena" size={16} />
                      <span class="truncate font-medium text-[var(--ink-primary)]">{blockTitle(item)}</span>
                    </a>
                    {#if lk.canonical_url && lk.domain !== 'are.na'}
                      <a class="inline-flex items-center gap-1 min-w-0 hover:underline" href={lk.canonical_url}
                        target="_blank" rel="noopener noreferrer" onclick={(e) => e.stopPropagation()}>
                        <span class="truncate">{lk.domain}</span><Icon name="external-link" size={12} />
                      </a>
                    {/if}
                  </div>
                {:else}
                  <div class="flex items-center justify-between gap-2 text-[11px] font-mono-meta text-[var(--ink-muted)]">
                    <span class="flex items-center gap-1.5 min-w-0">
                      {#if lk.favicon_url}
                        <img src={resolveAssetUrl(lk.favicon_url)} alt="" class="favicon w-3.5 h-3.5 shrink-0" />
                      {:else}
                        <Icon name="globe" size={12} />
                      {/if}
                      <span class="truncate">{lk.site_name || lk.domain}</span>
                    </span>
                    <a
                      href={lk.canonical_url || lk.url}
                      target="_blank"
                      rel="noopener noreferrer"
                      onclick={(e) => e.stopPropagation()}
                      class="p-0.5 rounded-sm text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition shrink-0"
                      title={`Open ${lk.domain}`}
                      aria-label={`Open ${lk.domain} in browser`}
                    >
                      <Icon name="external-link" size={11} />
                    </a>
                  </div>
                {/if}
                {#snippet label()}
                  {#if !arenaFile && lk.title}
                    <span class={expanded ? 'embed-title' : 'line-clamp-2 text-[13px] font-medium text-[var(--ink-primary)] leading-snug'}>{lk.title}</span>
                  {/if}
                  {#if paper}
                    {#if paper.authors}
                      <span class="text-[12px] leading-[1.45] text-[var(--ink-secondary)]" class:line-clamp-2={!expanded} title={paper.authors}>{paper.authors}</span>
                    {/if}
                    <span class="font-mono-meta text-[11px] text-[var(--ink-secondary)]">{paper.detail}</span>
                  {/if}
                  {#if !expanded && preview}
                    <span class="text-[12px] leading-[1.5] text-[var(--ink-secondary)] line-clamp-3">{preview}</span>
                  {/if}
                {/snippet}
                {#if full}
                  {#if (!arenaFile && lk.title) || (!expanded && preview)}
                    <button type="button" class="flex flex-col gap-1 text-left cursor-pointer [overflow-wrap:anywhere]"
                      aria-expanded={expanded} onclick={(e) => toggleEmbed(e, lk.id)}>
                      {@render label()}
                    </button>
                  {/if}
                  {#if expanded || expandable || showReader}
                    <div class="embed-actions">
                      {#if expanded || expandable}
                        <button type="button" aria-expanded={expanded} onclick={(e) => toggleEmbed(e, lk.id)}>
                          {expanded ? 'Collapse' : social ? 'Show full post' : 'Expand'}
                          <Icon name={expanded ? 'chevron-up' : 'chevron-down'} size={13} />
                        </button>
                      {/if}
                      {#if showReader && onOpenReader}
                        <button type="button" class:read={!expanded} onclick={() => onOpenReader(lk)}>
                          <Icon name="book-open" size={13} />{expanded ? 'Reader' : 'Read'}
                        </button>
                      {/if}
                      {#if content?.text}
                        <button type="button" onclick={(e) => copyEmbedText(e, content.text)}>
                          <Icon name="copy" size={13} />Copy text
                        </button>
                      {/if}
                      {#if expanded}
                        {@const isRefreshing = refreshingEmbedIds.has(lk.id)}
                        {@const isRefreshed = refreshedEmbedIds.has(lk.id)}
                        <button
                          type="button"
                          data-inline-refresh
                          disabled={isRefreshing}
                          title="Re-archive article from source"
                          aria-label="Refresh archived article"
                          onclick={(e) => { e.stopPropagation(); void refreshInlineEmbed(lk); }}
                        >
                          <Icon name={isRefreshed ? 'check' : 'refresh'} size={13} class={isRefreshing ? 'wzyrm-spin' : ''} />
                          <span>{isRefreshing ? 'Refreshing…' : isRefreshed ? 'Refreshed' : 'Refresh'}</span>
                        </button>
                      {/if}
                    </div>
                  {/if}
                {:else if !arenaFile && lk.title}
                  <a href={lk.canonical_url || lk.url} target="_blank" rel="noopener noreferrer"
                    class="hover:underline underline-offset-2 [overflow-wrap:anywhere]">{@render label()}</a>
                {/if}
              </div>
              {#if showThumb && lk.image_url}
                <a
                  href={lk.canonical_url || lk.url}
                  target="_blank"
                  rel="noopener noreferrer"
                  class={expanded ? 'embed-thumbnail' : 'sm:w-[196px] shrink-0 bg-[var(--bg-subtle)] overflow-hidden block border-t sm:border-t-0 sm:border-l border-[var(--border-hairline)] aspect-[16/10] sm:h-[132px]'}
                >
                  <img
                    src={resolveAssetUrl(lk.image_url)}
                    alt={lk.title || lk.domain}
                    loading="lazy"
                    onerror={() => { brokenEmbedImgs = new Set([...brokenEmbedImgs, lk.id]); }}
                    class="w-full h-full object-cover object-center block"
                  />
                </a>
              {/if}
            </div>
            {#if content}
              <div class:embed-body={!arenaFile} class:mt-2={!!arenaFile}>
                <RichText
                  body={paper ? content.blocks.slice(1) : content.blocks}
                  itemId={item.id}
                  article="inline"
                  media={lk.media}
                  mediaHydrated={Boolean(lk.media_hydrated)}
                  visualBundleUrl={lk.visual_bundle_url}
                  visualStyleUrl={lk.visual_style_url}
                  articleUrl={lk.canonical_url || lk.url}
                  omissions={lk.omissions}
                  onRefreshArticle={() => void refreshInlineEmbed(lk)}
                />
              </div>
            {/if}
          </div>
        {/if}
      {/each}
    </div>
  {/if}

  {#if downloadState && !(arenaDownload && arena.length && (isDownloadInFlight(downloadState) || arena.some((c) => c.message === downloadState?.error)))}
    {#if isDownloadInFlight(downloadState)}
      <div
        role="status"
        aria-live="polite"
        class="mt-2 inline-flex items-center gap-2 text-[11.5px] font-mono-meta text-[var(--ink-muted)]"
      >
        <svg class="w-3 h-3 text-[var(--ink-muted)] wzyrm-spin shrink-0" viewBox="0 0 16 16" fill="none" aria-hidden="true">
          <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.2" stroke-width="1.5" />
          <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
        </svg>
        <span>{downloadStatusLabel(downloadState)}</span>
      </div>
    {:else}
      <div
        role="status"
        class="mt-2 inline-flex items-center gap-2 max-w-full px-2.5 py-1.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-subtle)] text-[11.5px] text-[var(--ink-secondary)]"
      >
        <Icon
          name={arenaDownload ? 'info' : 'alert-circle'}
          size={13}
          class={arenaDownload ? 'text-[var(--ink-muted)]' : 'text-[var(--status-warn)]'}
        />
        <span class="min-w-0 leading-snug">{downloadStatusLabel(downloadState)}</span>
        {#if onRetryMedia && downloadState.retryable !== false}
          <button
            type="button"
            onclick={() => onRetryMedia(item)}
            class="px-2 py-0.5 rounded-sm border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] font-medium text-[var(--ink-primary)] inline-flex items-center gap-1 transition-[border-color,background-color] duration-100 cursor-pointer shrink-0"
          >
            <Icon name="refresh" size={11} />
            <span>Retry</span>
          </button>
        {/if}
      </div>
    {/if}
  {/if}

  {#if subset}
    <button type="button" aria-expanded={showAll} onclick={() => showAll = !showAll}
      class="mt-2 inline-flex items-center gap-1.5 px-2 py-1 rounded-md bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] text-[var(--ink-secondary)] text-[11.5px] tabular-nums cursor-pointer">
      Showing {visible.length} of {allAttachments.length} files ·
      <span class="font-medium text-[var(--ink-primary)]">{showAll ? 'Show matches' : 'Show all'}</span>
    </button>
  {/if}

  {#snippet imageTiles(tiles: Attachment[])}
    <div class:multi={tiles.length > 1} class={`mt-2 grid gap-1 ${imageGridClass(tiles.length)}`}>
      {#each tiles as img, imgIdx (img.id)}
        {@const isSel = selectedIds.has(img.id)}
        {@const thumbnail = thumbnailSource(img)}
        {@const intrinsicSvg = tiles.length === 1 && isSvgImage(img) && (!img.width || !img.height) && thumbnail && thumbnail !== failedThumbs[img.id]}
        {@const spanThreeFirst = tiles.length === 3 && imgIdx === 0}
        {@const tileBoxClass =
          tiles.length === 1
            ? 'max-w-full max-h-[380px] min-h-10 self-start'
            : tiles.length === 3
              ? spanThreeFirst
                ? 'row-span-2 h-full min-h-0'
                : 'h-full min-h-0'
              : tiles.length === 2 || tiles.length === 4
                ? 'aspect-[4/3]'
                : 'aspect-square'}
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div
          use:reservePreview={tiles.length === 1 && !intrinsicSvg ? img : null}
          data-attachment-id={img.id}
          draggable={!inTauri && !img.source_offline}
          onpointerenter={() => inTauri && prewarmDragAttachments([img], { eager: true })}
          onpointerdown={(e) => handleAttachmentPointerDown(e, img)}
          ondragstart={(e) => handleAttachmentDragStart(e, img)}
          oncontextmenu={(e) => {
            if (!item._queued) onAttachmentContextMenu?.(e, img, item, openTagEditor);
          }}
          class={`photo group/img relative overflow-hidden bg-[var(--bg-subtle)] select-none ${tileBoxClass}`}
          class:selected={isSel}
        >
          {#if !storageAvailable && failedMediaIds.has(img.id)}
            <div
              data-media-nas-offline={img.id}
              class="w-full h-full min-h-[120px] p-3.5 flex flex-col items-center justify-center text-center gap-2 bg-[var(--bg-subtle)]"
            >
              <Icon name="hard-drive" size={16} class="text-[var(--ink-muted)]" />
              <div class="text-[11.5px] leading-snug text-[var(--ink-secondary)] max-w-[240px]">
                This file is on {storageVolumeLabel || 'external storage'}, which is currently unavailable.
              </div>
              <div class="flex items-center gap-1.5 pt-0.5">
                {#if onReconnectStorage}
                  <button
                    type="button"
                    onclick={(e) => {
                      e.stopPropagation();
                      void onReconnectStorage?.();
                      retryMediaAttachment(img.id);
                    }}
                    class="h-6 px-2 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11px] font-medium transition cursor-pointer"
                  >
                    Reconnect
                  </button>
                {/if}
                <button
                  type="button"
                  onclick={(e) => {
                    e.stopPropagation();
                    retryMediaAttachment(img.id);
                  }}
                  class="h-6 px-2 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] font-medium text-[var(--ink-primary)] transition cursor-pointer"
                >
                  Try again
                </button>
              </div>
            </div>
          {:else}
            <button
              type="button"
              data-preview-id={img.id}
              class:thumbnail-edge={!isSel}
              onclick={(e) => { if (!selectAttachment(e, img)) onOpenLightbox(img, item); }}
              class={`w-full block text-left cursor-zoom-in ${intrinsicSvg ? 'relative' : 'absolute inset-0 h-full'}`}
            >
              {#if thumbnail && thumbnail !== failedThumbs[img.id]}
                <img
                  src={mediaUrlFor(thumbnail, img.id)}
                  class:svg-mat={isSvgImage(img)}
                  alt={img.metadata?.alt_text || img.filename}
                  loading="lazy"
                  draggable="false"
                  onerror={() => {
                    if (!storageAvailable && !img.source_offline) markMediaFailed(img.id);
                    else failedThumbs[img.id] = thumbnail;
                  }}
                  class={intrinsicSvg ? 'block w-full h-auto max-h-[380px] [aspect-ratio:auto_4/3]' :
                    tiles.length === 1 ? 'block w-full h-full object-contain' : 'block w-full h-full object-cover'}
                />
              {:else}
                <span class="flex justify-center text-[var(--ink-secondary)]" aria-label={img.filename}>
                  <Icon name="image" size={18} />
                </span>
              {/if}
            </button>
          {/if}

          {#if onToggleSelectAttachment}
            <button
              type="button"
              onpointerdown={(e) => e.stopPropagation()}
              onclick={(e) => selectAttachment(e, img, true)}
              class={`absolute top-2 left-2 w-[20px] h-[20px] rounded-[5px] border flex items-center justify-center transition cursor-pointer ${
                isSel
                  ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)] opacity-100'
                  : selectionMode
                    ? 'bg-[var(--media-control-bg)] border-[var(--media-control-border)] opacity-100'
                    : 'bg-[var(--media-control-bg)] border-[var(--media-control-border)] opacity-0 group-hover/img:opacity-100 focus:opacity-100'
              }`}
              aria-pressed={isSel}
              data-attachment-select={selectionMode}
              aria-label={isSel ? `Deselect ${img.filename}` : `Select ${img.filename}`}
              title="Select image (⌘/Ctrl+Click, Shift+Click range)"
            >
              {#if isSel}<Icon name="check" size={12} strokeWidth={2.4} />{/if}
            </button>
          {/if}

          {@render tagsFor(img, true)}
          <div class="pointer-events-none absolute bottom-1.5 right-1.5 opacity-0 group-hover/img:opacity-100 transition font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm bg-[var(--media-badge-bg)] text-[var(--media-badge-ink)]">
            {#if img.width && img.height}{img.width}×{img.height} · {/if}{formatBytes(img.size_bytes)}
          </div>
        </div>
      {/each}
    </div>
  {/snippet}

  {#snippet videoTiles(videos: Attachment[])}
    <div class="mt-2 space-y-2 max-w-[540px]">
      {#each videos as vid (vid.id)}
        {@const isSel = selectedIds.has(vid.id)}
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div
          data-attachment-id={vid.id}
          onpointerenter={() => inTauri && prewarmDragAttachments([vid], { eager: true })}
          oncontextmenu={(e) => {
            if (!item._queued) onAttachmentContextMenu?.(e, vid, item, openTagEditor);
          }}
          class={`group/vid relative rounded-lg overflow-hidden border transition ${
            isSel
              ? 'border-[var(--accent)] ring-2 ring-[var(--accent)]'
              : 'border-[var(--border-subtle)] bg-[var(--bg-media)]'
          }`}
        >
          {#if onToggleSelectAttachment}
            <button
              type="button"
              onclick={(e) => selectAttachment(e, vid, true)}
              class={`absolute top-2 left-2 z-10 w-[20px] h-[20px] rounded-[5px] border flex items-center justify-center transition cursor-pointer ${
                isSel
                  ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)] opacity-100'
                  : selectionMode
                    ? 'bg-[var(--media-control-bg)] border-[var(--media-control-border)] opacity-100'
                    : 'bg-[var(--media-control-bg)] border-[var(--media-control-border)] opacity-0 group-hover/vid:opacity-100 focus:opacity-100'
              }`}
              aria-pressed={isSel}
              data-attachment-select={selectionMode}
              aria-label={isSel ? `Deselect ${vid.filename}` : `Select ${vid.filename}`}
            >
              {#if isSel}<Icon name="check" size={12} strokeWidth={2.4} />{/if}
            </button>
          {/if}

          {#if vid.source_offline}
            <div class="p-4 text-xs text-[var(--status-warn)] bg-[var(--status-warn-soft)] font-mono-meta">
              Linked source offline: {vid.linked_path}
            </div>
          {:else if !storageAvailable && failedMediaIds.has(vid.id)}
            <div
              data-media-nas-offline={vid.id}
              class="p-5 flex flex-col items-center justify-center text-center gap-2 bg-[var(--bg-subtle)]"
            >
              <Icon name="hard-drive" size={16} class="text-[var(--ink-muted)]" />
              <div class="text-[12px] leading-snug text-[var(--ink-secondary)] max-w-[300px]">
                This file is on {storageVolumeLabel || 'external storage'}, which is currently unavailable.
              </div>
              <div class="flex items-center gap-1.5 pt-0.5">
                {#if onReconnectStorage}
                  <button
                    type="button"
                    onclick={(e) => {
                      e.stopPropagation();
                      void onReconnectStorage?.();
                      retryMediaAttachment(vid.id);
                    }}
                    class="h-6 px-2.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11px] font-medium transition cursor-pointer"
                  >
                    Reconnect
                  </button>
                {/if}
                <button
                  type="button"
                  onclick={(e) => {
                    e.stopPropagation();
                    retryMediaAttachment(vid.id);
                  }}
                  class="h-6 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] font-medium text-[var(--ink-primary)] transition cursor-pointer"
                >
                  Try again
                </button>
              </div>
            </div>
          {:else}
            <!-- svelte-ignore a11y_media_has_caption -->
            <video
              use:exclusiveVideo
              data-preview-id={vid.id}
              use:reservePreview={vid}
              src={mediaUrlFor(vid.content_url, vid.id)}
              poster={vid.thumb_url ? mediaUrlFor(vid.thumb_url, vid.id) : undefined}
              controls
              playsinline
              preload="metadata"
              onerror={() => {
                if (!storageAvailable && !vid.source_offline) {
                  markMediaFailed(vid.id);
                }
              }}
              class="w-full min-h-24 max-h-[400px] object-contain bg-[var(--bg-media)] block"
            ></video>
          {/if}

          {@render tagsFor(vid, true)}
          <div class="px-2.5 py-1.5 bg-[var(--bg-subtle)] flex items-center justify-between gap-2 text-[11px] font-mono-meta text-[var(--ink-muted)] border-t border-[var(--border-hairline)]">
            <div class="flex items-center gap-1.5 min-w-0">
              {#if !vid.source_offline}
                <div
                  role="button"
                  tabindex="0"
                  draggable={!inTauri}
                  onpointerdown={(e) => {
                    e.stopPropagation();
                    handleAttachmentPointerDown(e, vid);
                  }}
                  ondragstart={(e) => handleAttachmentDragStart(e, vid)}
                  class="p-0.5 rounded-sm text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-grab active:cursor-grabbing shrink-0"
                  title="Drag video file to export"
                  aria-label={`Drag ${vid.filename} to export`}
                >
                  <Icon name="grip" size={13} />
                </div>
              {/if}
              <button type="button" class="truncate text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] cursor-pointer hover:underline"
                data-preview-id={vid.id}
                title="Preview, capture frames or trim video" aria-label={`Preview ${vid.filename}`}
                onclick={() => onOpenLightbox(vid, item)}>{vid.filename}</button>
            </div>

            <div class="flex items-center gap-2 shrink-0">
              {#if vid.duration_ms}<span>{formatDuration(vid.duration_ms)}</span>{/if}
              <span>{formatBytes(vid.size_bytes)}</span>
              {#if onDownloadAttachment}
                <button
                  type="button"
                  onclick={() => onDownloadAttachment(vid)}
                  class="inline-flex items-center gap-1 text-[var(--accent)] hover:underline cursor-pointer"
                >
                  <Icon name="download" size={12} />
                  <span>Save</span>
                </button>
              {:else}
                <a
                  href={getDownloadUrl(vid.content_url)}
                  download={vid.filename}
                  onclick={() => recordFiles('download', [vid])}
                  class="inline-flex items-center gap-1 text-[var(--accent)] hover:underline"
                >
                  <Icon name="download" size={12} />
                  <span>Save</span>
                </a>
              {/if}
            </div>
          </div>
        </div>
      {/each}
    </div>
  {/snippet}

  {#snippet audioRows(audios: Attachment[])}
    <div class="mt-2 space-y-2">
      {#each audios as aud (aud.id)}
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div
          oncontextmenu={(e) => {
            if (!item._queued) onAttachmentContextMenu?.(e, aud, item, openTagEditor);
          }}
        >
          <AudioPlayer
            attachment={aud}
            {item}
            restoreLoop={restoreLoop?.source_attachment_id === aud.id ? restoreLoop : null}
            selected={selectedIds.has(aud.id)}
            {selectionMode}
            selectedGroup={selectedAttachments}
            {selectedPosts}
            {themeKey}
            auditionActive={auditionActive && firstAudio?.id === aud.id}
            auditionNonce={auditionActive && firstAudio?.id === aud.id ? auditionNonce : 0}
            auditionToggleNonce={auditionActive && firstAudio?.id === aud.id ? auditionToggleNonce : 0}
            onToggleSelect={onToggleSelectAttachment && ((file, e) => selectAttachment(e, file, true))}
            onDownload={onDownloadAttachment}
            {onDragError}
          />
          {@render tagsFor(aud, false)}
        </div>
      {/each}
    </div>
  {/snippet}

  {#snippet fileRows(files: Attachment[])}
    <div class="mt-2 flex flex-wrap gap-2">
      {#each files as f (f.id)}
        {@const isSel = selectedIds.has(f.id)}
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div
          data-preview-id={f.id}
          draggable={!inTauri && !f.source_offline}
          onpointerenter={() => inTauri && prewarmDragAttachments([f], { eager: true })}
          onpointerdown={(e) => handleAttachmentPointerDown(e, f)}
          ondragstart={(e) => handleAttachmentDragStart(e, f)}
          oncontextmenu={(e) => {
            if (!item._queued) onAttachmentContextMenu?.(e, f, item, openTagEditor);
          }}
          onclick={(e) => {
            if (selectAttachment(e, f)) return;
            if (isPDF(f) && !f.source_offline) {
              e.stopPropagation();
              onOpenLightbox(f, item);
            } else if (onInspectAttachment) {
              e.stopPropagation();
              onInspectAttachment(f, item);
            }
          }}
          class={`group/file flex items-center gap-2.5 px-2.5 py-2 rounded-lg border transition-[background-color,border-color] min-w-0 max-w-[min(100%,28rem)] select-none ${
            f.source_offline
              ? 'border-[var(--status-warn)]/35 bg-[var(--status-warn-soft)] text-[var(--status-warn)] cursor-pointer'
              : isSel
                ? 'border-[var(--accent)] ring-2 ring-[var(--accent)] bg-[var(--accent-soft)] cursor-pointer'
                : 'border-[var(--border-subtle)] bg-[var(--bg-subtle)] hover:border-[var(--border-strong)] text-[var(--ink-primary)] cursor-pointer'
          }`}
          title={f.filename}
        >
          {#if onToggleSelectAttachment}
            <button
              type="button"
              onpointerdown={(e) => e.stopPropagation()}
              onclick={(e) => selectAttachment(e, f, true)}
              class={`w-[18px] h-[18px] rounded-[5px] border flex items-center justify-center shrink-0 transition cursor-pointer ${
                isSel
                  ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)] opacity-100'
                  : selectionMode
                    ? 'border-[var(--ink-muted)] bg-[var(--bg-canvas)] opacity-100'
                    : 'border-[var(--ink-muted)] bg-[var(--bg-canvas)] opacity-0 group-hover/file:opacity-100 focus:opacity-100'
              }`}
              aria-pressed={isSel}
              data-attachment-select={selectionMode}
              aria-label={isSel ? `Deselect ${f.filename}` : `Select ${f.filename}`}
            >
              {#if isSel}<Icon name="check" size={11} strokeWidth={2.3} />{/if}
            </button>
          {/if}

          <FileTypeIcon filename={f.filename} localPath={f.linked_path} size={36} />

          <div class="min-w-0 flex-1">
            <button type="button" data-preview-id={f.id} aria-label={isPDF(f) ? "Preview " + f.filename : f.filename} class="block max-w-full text-xs font-medium text-[var(--ink-primary)] truncate cursor-pointer">
              {f.filename}
            </button>
            <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)]">
              {fileExtension(f.filename)} · {formatBytes(f.size_bytes)}
              {#if f.storage_mode === 'linked'}
                · linked {f.source_offline ? '(offline)' : ''}
              {:else if f.storage_mode === 'cow_clone'}
                · CoW
              {/if}
            </div>
            {@render tagsFor(f, false)}
          </div>

          {#if !f.source_offline}
            {#if onDownloadAttachment}
              <button
                type="button"
                onpointerdown={(e) => e.stopPropagation()}
                onclick={(e) => {
                  e.stopPropagation();
                  onDownloadAttachment(f);
                }}
                class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer shrink-0"
                title="Download"
                aria-label={`Download ${f.filename}`}
              >
                <Icon name="download" size={14} />
              </button>
            {:else}
              <a
                href={getDownloadUrl(f.content_url)}
                download={f.filename}
                onpointerdown={(e) => e.stopPropagation()}
                onclick={(e) => { e.stopPropagation(); recordFiles('download', [f]); }}
                class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition shrink-0"
                title="Download"
                aria-label={`Download ${f.filename}`}
              >
                <Icon name="download" size={14} />
              </a>
            {/if}
          {/if}
        </div>
      {/each}
    </div>
  {/snippet}

  {#each groups as group (group.files[0].id)}
    {#if group.kind === 'image'}
      {@render imageTiles(group.files)}
    {:else if group.kind === 'video'}
      {@render videoTiles(group.files)}
    {:else if group.kind === 'audio'}
      {@render audioRows(group.files)}
    {:else}
      {@render fileRows(group.files)}
    {/if}
  {/each}
  {#if longGallery}
    <button type="button" class="mt-2 flex items-center gap-1 text-xs font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] cursor-pointer"
      aria-expanded={galleryExpanded} onclick={() => galleryExpanded = !galleryExpanded}>
      {galleryExpanded ? 'Show fewer files' : 'Show all ' + visible.length + ' files'}
      <Icon name={galleryExpanded ? 'chevron-up' : 'chevron-down'} size={14} />
    </button>
  {/if}
  {#if videos.length}
    <MediaToolsPrompt missingPreview={videos.some(v => !v.source_offline && (!v.thumb_url || !v.sprite_url))} />
  {/if}

  <!-- Cross-channel Item References -->
  {#if collection.length}
    <div class="mt-2 flex flex-wrap gap-2" data-wzyrm-part="shelf-collection">
      {#each collection as entry (entry.key)}
        {@const target = entry.item}
        {@const file = entry.attachment || target.attachments?.[0]}
        {@const files = shelfFiles([entry])}
        {@const original = item.refs?.find((ref) => ref.target_item_id === target.id)?.target ?? target}
        <button type="button" data-reference-trigger class="flex gap-2 items-center max-w-full px-1.5 py-1 rounded-md hover:bg-[var(--bg-hover)] cursor-grab text-left"
          title={itemTitle(target, file)}
          draggable={!isTauri()}
          onpointerdown={(e) => { e.stopPropagation(); handleAttachmentPointerDown(e, entry.attachment ?? original, original); }}
          ondragstart={(e) => handleAttachmentDragStart(e, entry.attachment ?? original, original)}
          onclick={(e) => {
            e.stopPropagation();
            if (file && (file.kind === 'image' || file.kind === 'video')) onOpenLightbox(file, original);
            else if (file) onInspectAttachment?.(file, original);
            else onInspectItem?.(original);
          }}
          oncontextmenu={(e) => {
            e.preventDefault();
            e.stopPropagation();
            if (entry.attachment) onAttachmentContextMenu?.(e, entry.attachment, original);
            else onItemContextMenu?.(e, original);
          }}
        >
          <AssetThumbnail item={target} attachment={file} size={38} edge />
          <span class="min-w-0 max-w-40">
            <span class="block text-xs truncate">{itemTitle(target, file)}</span>
            <span class="block text-[11px] text-[var(--ink-muted)] truncate">{channelLabel(target.channel_slug)}{files.length > 1 ? ` · ${files.length} files` : ''}</span>
          </span>
        </button>
      {/each}
    </div>
  {:else if item.metadata?.kind === 'shelf_collection' || source?.derived_kind === 'tab_collection'}
    <div class="mt-2 text-xs text-[var(--ink-muted)]">Referenced items unavailable</div>
  {:else if !source && references.length}
    <div class="mt-2 space-y-1.5 border-l-2 border-[var(--border-strong)] pl-3">
      {#each references as ref (ref.target_item_id)}
        {#if ref.target}
          <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/60 p-2.5 flex items-start gap-3">
            {#if ref.target.attachments?.[0]?.kind === 'image'}
              {@const file = ref.target.attachments[0]}
              <button
                type="button"
                data-reference-trigger
                draggable={!inTauri && !file.source_offline}
                onpointerenter={() => inTauri && prewarmDragAttachments([file], { eager: true })}
                onpointerdown={(e) => handleAttachmentPointerDown(e, file, ref.target!)}
                ondragstart={(e) => handleAttachmentDragStart(e, file, ref.target!)}
                aria-label={`Preview ${file.filename}`} onclick={() => onOpenLightbox(file, ref.target!)}
                class="w-12 h-12 rounded-md overflow-hidden shrink-0 bg-[var(--bg-subtle)] border border-[var(--border-hairline)] cursor-zoom-in"
              >
                <AssetThumbnail item={ref.target} attachment={file} fill size={48} />
              </button>
            {/if}
            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-2 text-[10.5px] font-mono-meta text-[var(--ink-muted)] mb-0.5">
                <button
                  type="button"
                  onclick={() => onJumpChannel(ref.target!.channel_slug || '')}
                  class="text-[var(--accent)] hover:underline cursor-pointer"
                >
                  {channelLabel(ref.target.channel_slug)}
                </button>
                <time datetime={ref.target.created_at} title={formatTimeExact(ref.target.created_at)}>{formatTimeShort(ref.target.created_at)}</time>
              </div>
              {#if ref.target.body}
                <div class="text-xs max-h-8 overflow-hidden"><RichText body={ref.target.body} compact /></div>
              {/if}
              {#if ref.target.attachments && ref.target.attachments.length > 0}
                <div class="mt-1 font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">
                  {ref.target.attachments.map((a) => a.filename).join(', ')}
                </div>
              {/if}
            </div>
          </div>
        {/if}
      {/each}
    </div>
  {/if}

  {#if visibleTags.length || addingTag || showReplies}
    <div class="mt-1.5 flex items-center flex-wrap gap-1.5"
      onfocusout={(e) => {
        if (addingTag && !tagDraft.trim() && !e.currentTarget.contains(e.relatedTarget as Node | null)) addingTag = false;
      }}>
      {#each visibleTags as tg (tg.id)}
        {@const isAuto = tg.source === 'auto'}
        <span
          title={isAuto ? 'Auto-tagged' : undefined}
          class={`inline-flex items-center gap-1 max-w-full font-mono-meta text-[11px] px-1.5 py-0.5 rounded-sm ${
            isAuto
              ? 'border border-dashed border-[var(--border-subtle)] bg-transparent text-[var(--ink-secondary)]'
              : 'bg-[var(--bg-subtle)] text-[var(--ink-secondary)]'
          }`}
        >
          <button
            type="button"
            onclick={() => onClickTag(tg.name)}
            class="min-w-0 hover:text-[var(--ink-primary)] cursor-pointer"
          >
            <TagLabel name={tg.name} />
          </button>
          {#if addingTag && !item._queued}
            <button
              type="button"
              onmousedown={(e) => e.preventDefault()}
              onkeydown={(e) => {
                if (e.key === 'Escape') {
                  e.preventDefault();
                  closeTagEditor();
                }
              }}
              onclick={() => { onRemoveTag(item, tg.name); tagInput?.focus(); }}
              class="tag-remove grid place-items-center self-stretch -my-0.5 -mr-1.5 w-[18px] text-[var(--ink-muted)] cursor-pointer"
              aria-label={isAuto ? `Dismiss auto-tag ${tg.name}` : `Remove tag ${tg.name}`}
            >
              <Icon name="x" size={10} />
            </button>
          {/if}
        </span>
      {/each}

      {#if addingTag}
        <TagInput bind:this={tagInput} variant="card" bind:draft={tagDraft} onAdd={(tags) => onAddTag(item, tags)}
          onClose={closeTagEditor} />
      {/if}

      {#if showReplies}
        <button
          type="button"
          onclick={() => onOpenThread(item)}
          class="ml-auto inline-flex items-center gap-1 font-mono-meta text-[11px] px-2 py-0.5 rounded-md bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer"
        >
          <Icon name="reply" size={12} />
          <span>{replies} {replies === 1 ? 'reply' : 'replies'}</span>
        </button>
      {/if}
    </div>
  {/if}
</article>

<style>
  .link-card {
    overflow: hidden;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-card);
    background: color-mix(in srgb, var(--bg-subtle) 55%, transparent);
    transition: border-color 100ms;
  }
  .link-card:not(.expanded):hover { border-color: var(--border-strong); }
  .link-card.expanded {
    --embed-inset: clamp(14px, 3vw, 22px);
    container-type: inline-size;
    scroll-margin-block: 12px;
  }
  .embed-header { padding: 12px var(--embed-inset); }
  .embed-title {
    color: var(--ink-primary);
    font-size: 18px;
    font-weight: 600;
    line-height: 1.3;
    letter-spacing: -.02em;
    text-wrap: balance;
  }
  .embed-thumbnail {
    flex: none;
    width: min(24%, 112px);
    aspect-ratio: 16/10;
    overflow: hidden;
    border-radius: var(--radius-control);
    margin-right: var(--embed-inset);
  }
  @container (max-width: 390px) {
    .embed-thumbnail { display: none; }
  }
  .embed-actions, .embed-actions button { display: flex; align-items: center; }
  .embed-actions { gap: 4px 12px; flex-wrap: wrap; padding-top: 4px; }
  .embed-actions button {
    gap: 4px;
    height: 21px;
    color: var(--ink-secondary);
    font: 500 11.5px/1.3 var(--font-sans);
    border-radius: 4px;
    cursor: pointer;
  }
  .embed-actions .read {
    padding: 0 7px;
    background: var(--bg-canvas);
    border: 1px solid var(--border-subtle);
  }
  .embed-actions button:hover { color: var(--ink-primary); }
  .embed-actions button:disabled { opacity: 0.6; cursor: default; }
  .embed-actions .read:hover { border-color: var(--border-strong); }
  .embed-body {
    background: var(--bg-canvas);
    border-top: 1px solid var(--border-hairline);
    padding: 18px var(--embed-inset) 22px;
  }
  .photo { border-radius: var(--radius-card); }
  .photo > [data-preview-id] { border-radius: inherit; }
  .photo.selected::after {
    content: '';
    position: absolute;
    inset: 0;
    border: 2px solid var(--accent);
    border-radius: inherit;
    pointer-events: none;
  }
  .card-actions {
    position: absolute;
    top: 2px;
    right: 8px;
    z-index: 2;
    display: flex;
    align-items: center;
    gap: 2px;
    padding: 2px;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-control);
    background: var(--bg-elevated);
    box-shadow: var(--shadow-toolbar);
    opacity: 0;
    pointer-events: none;
    transition: opacity 90ms;
  }
  [data-grouped] .card-actions { top: var(--group-actions-top, -26px); }
  article:is(:hover, :focus-visible) .card-actions, .card-actions:focus-within, .card-actions.dragging {
    opacity: 1;
    pointer-events: auto;
  }
  .card-actions button {
    display: grid;
    place-items: center;
    width: 24px;
    height: 24px;
    border-radius: 4px;
    cursor: pointer;
    color: var(--ink-secondary);
  }
  .card-actions button:enabled:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .card-actions button:disabled { opacity: 0.4; cursor: default; }
  .card-actions button:focus-visible { outline: 2px solid var(--accent); }
  .card-actions button[aria-pressed="true"] { color: var(--accent); }
  [data-capture-meta] { cursor: grab; }
  .card-actions button[data-move-item-grip] { cursor: grab; touch-action: none; }
  .card-actions button[data-move-item-grip]:active { cursor: grabbing; }
  @media (hover: none), (width < 48rem) {
    [data-capture-meta] { min-height: 32px; padding-right: 40px; }
    .card-actions {
      top: 0;
      right: 0;
      padding: 0;
      opacity: 1;
      pointer-events: auto;
      border: none;
      box-shadow: none;
      background: transparent;
    }
    .card-actions button:not([aria-haspopup]), .continuation .card-actions time { display: none; }
    .card-actions button { width: 44px; height: 44px; }
    [data-grouped] .card-actions { top: 0; }
    [data-grouped]:not(.continuation) .card-actions { left: 12px; justify-content: space-between; }
    .card-actions time { padding: 0; }
    [data-grouped]:not(.continuation) { padding-top: 40px; }
    .continuation { min-height: 44px; padding-block: 11px; }
    .continuation .card-actions { position: relative; float: right; margin: -11px -4px 0 4px; }
  }
  @media (width < 48rem), (pointer: coarse) and (width < 64rem) and (height < 32rem) {
    article { padding-inline: 4px; }
    .link-card, .multi { max-width: none; }
    [data-grouped]:not(.continuation) .card-actions { left: 4px; }
  }
</style>
