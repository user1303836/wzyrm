<script lang="ts">
  import { shelfBadge, useShelfMembership } from '../lib/shelfMembership.svelte';
  import { thumbnailSource } from '../lib/imagePreview';
  import { copyFeedback } from '../lib/copyFeedback';
  import ExpiryBadge from './ExpiryBadge.svelte';
  import { channelLabel } from '../lib/channels';
  import { fromOtherDevice, type DeviceIdentity } from '../lib/transfers';
  import TagInput from './TagInput.svelte';
  import AttachmentTags from './AttachmentTags.svelte';
  import { matchedAttachments } from '../lib/tags';
  import type { Attachment, Item, LinkEmbed } from '../lib/types';
  import { fileExtension, formatBytes, formatDuration, formatTimeExact, formatTimeShort } from '../lib/format';
  import { getDownloadUrl, resolveAssetUrl } from '../lib/api';
  import {
    workspaceSelection,
    beginNativePointerDrag,
    isTauri,
    prewarmDragAttachments,
    setBrowserAttachmentDragData
  } from '../lib/native';
  import { beginChannelMovePointerDrag, type DragPreviewPayload, type DragPreviewThumb } from '../lib/dragPreview';
  import { savedRegionFile, pieceLabel, provenance, type MediaPiece, type Piece } from '../lib/pieces';
  import { itemTitle } from '../lib/quickFind';
  import { recordFiles } from '../lib/usage';
  import { exclusiveVideo } from '../lib/mediaPlayback';
  import { copyAttachments, copyTextWithFallback } from '../lib/assetActions';
  import { arenaCaption, arenaCollections, blockTitle, collectionLink, inlineArenaFile, isArenaBlock, type OpenArena } from '../lib/arena';
  import ArenaCollectionCard from './ArenaCollectionCard.svelte';
  import AudioPlayer from './AudioPlayer.svelte';
  import FileTypeIcon from './FileTypeIcon.svelte';
  import { collectionEntries, itemDragFiles, shelfFiles } from '../lib/shelf';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import Icon from './Icon.svelte';
  import RichText from './RichText.svelte';
  import { markdownTags, parseMarkdown } from '../lib/markdown';
  import TagLabel from './TagLabel.svelte';
  import { postActionLabels } from '../lib/actionLabels';
  import MediaToolsPrompt from './MediaToolsPrompt.svelte';
  import { useMediaTools } from '../lib/mediaTools.svelte';
  import { downloadStatusLabel, isDownloadInFlight, type DownloadState } from '../lib/downloads';

  let {
    item,
    device,
    grouped = false,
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

  const source = $derived(provenance(item));
  const references = $derived(item.refs?.filter(ref => ref.relation !== 'copy' && ref.target) ?? []);
  const savedRegion = $derived(savedRegionFile(item));
  const collection = $derived(collectionEntries(item));
  const selectedFiles = $derived(selectedAttachments.filter((att) => att.item_id === item.id));
  const onShelf = useShelfMembership();
  let showActionIcons = $state(false);
  let addingTag = $state(false);
  let tagDraft = $state('');
  let tagInput: TagInput | undefined = $state();
  let expandedEmbedIds = $state<Set<string>>(new Set());
  let brokenEmbedImgs = $state<Set<string>>(new Set());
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
  const blocks = $derived(caption && source?.derived_kind !== 'article_quote' ? parseMarkdown(caption) : []);
  const visibleTags = $derived.by(() => {
    const tags = item.tags ?? [];
    if (addingTag || !tags.length || source?.derived_kind === 'article_quote') return tags;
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
  const audios = $derived(visible.filter((a) => a.kind === 'audio'));
  const files = $derived(visible.filter((a) => a.kind === 'document' || a.kind === 'file'));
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

  const imageGridClass = $derived.by(() => {
    const n = images.length;
    if (n === 1) return 'grid-cols-1 max-w-[440px]';
    if (n === 2) return 'grid-cols-2 max-w-[540px]';
    if (n === 3) return 'grid-cols-2 grid-rows-2 h-[280px] sm:h-[310px] max-w-[540px]';
    if (n === 4) return 'grid-cols-2 max-w-[520px]';
    return 'grid-cols-3 max-w-[560px]';
  });

  function embedFullText(lk: LinkEmbed): string {
    return lk.article_text?.trim() || lk.article_markdown?.trim() || lk.description?.trim() || '';
  }

  function embedPreviewText(lk: LinkEmbed): string {
    return lk.description?.trim() || lk.article_text?.trim() || lk.article_markdown?.trim() || '';
  }

  function hasPreview(link: LinkEmbed) {
    return link.title || embedPreviewText(link) || link.article_markdown ||
      (!hasVisualAttachments && link.image_url && !brokenEmbedImgs.has(link.id));
  }

  function isSocialDomain(domain: string): boolean {
    const d = (domain || '').toLowerCase().replace(/^www\./, '');
    return (
      d === 'x.com' ||
      d === 'twitter.com' ||
      d === 'fxtwitter.com' ||
      d === 'vxtwitter.com' ||
      d === 'bsky.app' ||
      d === 'instagram.com' ||
      d === 'tiktok.com' ||
      d === 'threads.net' ||
      d === 'youtube.com' ||
      d === 'youtu.be' ||
      d === 'soundcloud.com'
    );
  }

  function embedIsExpandable(lk: LinkEmbed): boolean {
    const full = embedFullText(lk);
    if (!full) return false;
    const desc = lk.description?.trim() || '';
    if (full.length > desc.length + 12) return true;
    if (full.length > 150) return true;
    if (full.includes('\n')) return true;
    return false;
  }

  function embedShowReaderButton(lk: LinkEmbed): boolean {
    if (!lk.article_markdown?.trim() || !onOpenReader) return false;
    if (isArenaBlock(lk.url) || !isSocialDomain(lk.domain)) return true;
    return lk.article_markdown.trim().length > 900;
  }

  function toggleEmbedExpanded(lk: LinkEmbed) {
    if (!embedFullText(lk)) return;
    const next = new Set(expandedEmbedIds);
    if (next.has(lk.id)) next.delete(lk.id);
    else next.add(lk.id);
    expandedEmbedIds = next;
  }

  function handleEmbedCardClick(e: MouseEvent, lk: LinkEmbed) {
    if (!embedFullText(lk)) return;
    const target = e.target;
    if (target instanceof Element && target.closest('a, button')) return;
    const sel = window.getSelection?.()?.toString();
    if (sel && sel.trim().length > 0) return;
    e.stopPropagation();
    toggleEmbedExpanded(lk);
  }

  async function copyEmbedText(e: MouseEvent, lk: LinkEmbed) {
    e.stopPropagation();
    const text = embedFullText(lk);
    if (!text) return;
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

  async function copyContent(event: MouseEvent) {
    const done = copyFeedback(event);
    const text = item.body || item.links?.[0]?.url;
    const file = savedRegion || visible[0];
    try {
      if (selectedFiles.length) await copyAttachments(selectedFiles);
      else if (text) {
        if (!await copyTextWithFallback(text, item.id)) return onDragError?.('Copy failed');
      }
      else if (savedRegion && tools.missing) return regionPrompt?.show();
      else if (file) await copyAttachments([file]);
      else return;
      done();
    } catch { onDragError?.('Copy failed'); }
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

  function handleImageTileClick(e: MouseEvent, img: Attachment) {
    if (e.shiftKey && onRangeSelectAttachment) {
      e.preventDefault();
      onRangeSelectAttachment(img, images);
      return;
    }
    if ((e.metaKey || e.ctrlKey) && onToggleSelectAttachment) {
      e.preventDefault();
      onToggleSelectAttachment(img);
      return;
    }
    onOpenLightbox(img, item);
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
  onpointerdown={(e) => {
    if (!(e.target instanceof Element) || e.target.closest('button, a, input, [role="button"]')) return;
    if (e.target === e.currentTarget || e.target.closest('[data-capture-meta]')) handleMoveItemPointerDown(e);
  }}
  data-keep-mounted={addingTag || showAll || expandedEmbedIds.size > 0 || draggingMove || undefined}
  onpointerenter={() => (showActionIcons = true)}
  onfocusin={() => (showActionIcons = true)}
  onclick={(e) => {
    if (e.target instanceof Element && e.target.closest('[data-message-body] :is(a, button, pre)')) return;
    if (window.getSelection()?.isCollapsed !== false) onFocusItem?.(item);
  }}
  oncontextmenu={(e) => {
    if (!item._queued) onItemContextMenu?.(e, item, openTagEditor);
  }}
  class={`group relative rounded-lg px-3 ${grouped ? 'py-1' : 'py-2'} transition-colors ${
    highlighted ? 'item-jump-highlight' : ''
  } ${
    focused ? 'ring-1 ring-[var(--accent-border)] focus-visible:ring-0 bg-[var(--bg-hover)]/45' : ''
  } ${
    item._queued
      ? 'bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/30'
      : item.pinned
        ? "hover:bg-[var(--bg-hover)]/50 before:content-[''] before:absolute before:left-0 before:top-2 before:bottom-2 before:w-[2px] before:rounded-full before:bg-[var(--accent)]"
        : 'hover:bg-[var(--bg-hover)]/45'
  }`}
>
  {#if !grouped}
    <div data-capture-meta class="@container/meta flex items-center min-w-0 whitespace-nowrap gap-1.5 text-[11px] mb-1">
      {#if item.author_kind !== 'user'}
        <span title={item.author_name || item.author_kind} class="inline-flex items-center min-w-0 gap-1 px-1.5 py-0.5 rounded-sm bg-[var(--accent-soft)] text-[var(--accent)] font-medium font-mono-meta text-[10.5px]">
          <Icon name="cpu" size={11} />
          <span class="truncate">{item.author_name || item.author_kind}</span>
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

      {#if item.expires_at}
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
  {#if !item._queued}
    <div class="card-actions" class:dragging={draggingMove}>
      {#if grouped}
        <time class="font-mono-meta text-[11px] text-[var(--ink-muted)] px-1.5"
          datetime={item.created_at} title={formatTimeExact(item.created_at)}>{formatTimeShort(item.created_at)}</time>
      {/if}
      <button type="button" onclick={copyContent} data-tip
        aria-label={selectedFiles.length ? 'Copy selected files' : 'Copy content'}>
        {#if showActionIcons}<Icon name="copy" size={14} />{/if}
      </button>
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
        title={`From ${pieceLabel(source)}`}>
        <Icon name="reply" size={13} /><span class="truncate">From {pieceLabel(source)}</span>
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

  {#if savedRegion}<MediaToolsPrompt bind:this={regionPrompt} />{/if}
  {#if source?.derived_kind === 'article_quote'}
    <blockquote class="border-l-2 border-[var(--border-strong)] pl-3 text-[13.5px] whitespace-pre-wrap break-words">{source.quote}</blockquote>
    {#if /^https?:\/\//i.test(source.source_url)}
      <a class="block text-xs mt-1 pl-3 text-[var(--accent)] truncate hover:underline" href={source.source_url} target="_blank" rel="noopener noreferrer">{source.source_title || source.source_url}</a>
    {/if}
  {:else if caption}
    <RichText body={blocks} itemId={item.id} {onClickTag} {onJumpChannel} />
  {/if}

  {#if onOpenArena && arena.length}
    <div class="mt-1 space-y-2">
      {#each arena as collection (collection.slug)}
        <ArenaCollectionCard {item} {collection} onOpen={onOpenArena} onRetry={onRetryMedia} />
      {/each}
    </div>
  {/if}

  {#if source?.derived_kind !== 'article_quote' && links && links.length > 0}
    <div class="mt-2 space-y-2">
      {#each links as lk (lk.id)}
        {@const fullText = embedFullText(lk)}
        {@const previewText = embedPreviewText(lk)}
        {@const showThumb = !hasVisualAttachments && Boolean(lk.image_url) && !brokenEmbedImgs.has(lk.id)}
        {@const expanded = expandedEmbedIds.has(lk.id)}
        {@const expandable = embedIsExpandable(lk)}
        {@const showReader = embedShowReaderButton(lk)}
        {@const hasTextBody = fullText.length > 0}
        {#if hasPreview(lk)}
          <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
          <div
            data-link-embed={lk.id}
            data-embed-expanded={expanded ? 'true' : 'false'}
            role={hasTextBody ? 'button' : undefined}
            tabindex={hasTextBody ? 0 : undefined}
            onclick={(e) => handleEmbedCardClick(e, lk)}
            onkeydown={(e) => {
              if (!hasTextBody) return;
              if (e.target !== e.currentTarget) return;
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                toggleEmbedExpanded(lk);
              }
            }}
            class={arenaFile ? 'max-w-[580px]' : `flex flex-col sm:flex-row rounded-lg overflow-hidden border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 hover:border-[var(--border-strong)] transition ${
              hasVisualAttachments ? 'max-w-[580px]' : 'max-w-[620px]'
            } ${hasTextBody ? 'cursor-pointer' : ''}`}
          >
            <div class={`flex-1 min-w-0 flex flex-col justify-center gap-1 ${arenaFile ? '' : 'px-3 py-2.5'}`}>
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

                {#if lk.title}
                  <div class="text-[13px] font-medium text-[var(--ink-primary)] leading-snug line-clamp-2">
                    {#if !hasTextBody}
                      <a
                        href={lk.canonical_url || lk.url}
                        target="_blank"
                        rel="noopener noreferrer"
                        class="hover:underline underline-offset-2"
                      >
                        {lk.title}
                      </a>
                    {:else}
                      {lk.title}
                    {/if}
                  </div>
                {/if}
              {/if}
              {#if expanded && fullText}
                <div class="mt-0.5 text-[12.5px] leading-[1.6] text-[var(--ink-primary)] whitespace-pre-wrap break-words select-text">
                  {fullText}
                </div>
                <div class="pt-1.5 flex items-center flex-wrap gap-1.5">
                  <button
                    type="button"
                    onclick={(e) => copyEmbedText(e, lk)}
                    class="inline-flex items-center gap-1 px-2 py-0.5 rounded-sm bg-[var(--bg-canvas)] border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[11px] font-medium text-[var(--ink-primary)] transition cursor-pointer"
                  >
                    <Icon name="copy" size={11} />
                    <span>Copy text</span>
                  </button>
                  {#if showReader && onOpenReader}
                    <button
                      type="button"
                      onclick={(e) => {
                        e.stopPropagation();
                        onOpenReader(lk);
                      }}
                      class="inline-flex items-center gap-1 px-2 py-0.5 rounded-sm bg-[var(--bg-canvas)] border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[11px] font-medium text-[var(--ink-primary)] transition cursor-pointer"
                    >
                      <Icon name="book-open" size={11} />
                      <span>Reader</span>
                    </button>
                  {/if}
                  <button
                    type="button"
                    onclick={(e) => {
                      e.stopPropagation();
                      toggleEmbedExpanded(lk);
                    }}
                    class="ml-auto inline-flex items-center gap-0.5 text-[11px] font-mono-meta text-[var(--ink-muted)] hover:text-[var(--ink-primary)] transition cursor-pointer"
                  >
                    <span>Collapse</span>
                    <Icon name="chevron-up" size={11} />
                  </button>
                </div>
              {:else}
                {#if previewText}
                  <div class="text-[12px] leading-[1.5] text-[var(--ink-secondary)] line-clamp-3 break-words">
                    {previewText}
                  </div>
                {/if}
                {#if expandable || showReader}
                  <div class="pt-1 flex items-center gap-2">
                    {#if expandable}
                      <span class="inline-flex items-center gap-0.5 text-[11px] font-mono-meta text-[var(--ink-muted)]">
                        <span>{isSocialDomain(lk.domain) ? 'Show full post' : 'Expand'}</span>
                        <Icon name="chevron-down" size={11} />
                      </span>
                    {/if}
                    {#if showReader && onOpenReader}
                      <button
                        type="button"
                        onclick={(e) => {
                          e.preventDefault();
                          e.stopPropagation();
                          onOpenReader(lk);
                        }}
                        class="inline-flex items-center gap-1 px-2 py-0.5 rounded-sm bg-[var(--bg-canvas)] border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[11px] font-medium text-[var(--ink-primary)] transition cursor-pointer"
                      >
                        <Icon name="book-open" size={11} />
                        <span>Read</span>
                      </button>
                    {/if}
                  </div>
                {/if}
              {/if}
            </div>

            {#if showThumb && lk.image_url}
              <a
                href={lk.canonical_url || lk.url}
                target="_blank"
                rel="noopener noreferrer"
                onclick={(e) => e.stopPropagation()}
                class={`sm:w-[196px] shrink-0 bg-[var(--bg-subtle)] overflow-hidden block border-t sm:border-t-0 sm:border-l border-[var(--border-hairline)] ${
                  expanded
                    ? 'aspect-[16/10] sm:aspect-auto sm:h-[112px] sm:self-start sm:border-b'
                    : 'aspect-[16/10] sm:h-[132px]'
                }`}
              >
                <img
                  src={resolveAssetUrl(lk.image_url)}
                  alt={lk.title || lk.domain}
                  loading="lazy"
                  onerror={() => {
                    brokenEmbedImgs = new Set([...brokenEmbedImgs, lk.id]);
                  }}
                  class="w-full h-full object-cover object-center block"
                />
              </a>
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

  {#if images.length > 0}
    <div class={`mt-2 grid gap-1 ${imageGridClass}`}>
      {#each images as img, imgIdx (img.id)}
        {@const isSel = selectedIds.has(img.id)}
        {@const thumbnail = thumbnailSource(img)}
        {@const spanThreeFirst = images.length === 3 && imgIdx === 0}
        {@const tileBoxClass =
          images.length === 1
            ? 'max-w-full max-h-[380px] min-h-10 self-start'
            : images.length === 3
              ? spanThreeFirst
                ? 'row-span-2 h-full min-h-0'
                : 'h-full min-h-0'
              : images.length === 2 || images.length === 4
                ? 'aspect-[4/3]'
                : 'aspect-square'}
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div
          use:reservePreview={images.length === 1 ? img : null}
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
              onclick={(e) => handleImageTileClick(e, img)}
              class="absolute inset-0 w-full h-full block text-left cursor-zoom-in"
            >
              {#if thumbnail && thumbnail !== failedThumbs[img.id]}
                <img
                  src={mediaUrlFor(thumbnail, img.id)}
                  alt={img.filename}
                  loading="lazy"
                  draggable="false"
                  onerror={() => {
                    if (!storageAvailable && !img.source_offline) markMediaFailed(img.id);
                    else failedThumbs[img.id] = thumbnail;
                  }}
                  class={images.length === 1 ? 'block w-full h-full object-contain' : 'block w-full h-full object-cover'}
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
              onclick={(e) => {
                e.stopPropagation();
                if (e.shiftKey && onRangeSelectAttachment) {
                  onRangeSelectAttachment(img, images);
                } else {
                  onToggleSelectAttachment(img);
                }
              }}
              class={`absolute top-2 left-2 w-[20px] h-[20px] rounded-[5px] border flex items-center justify-center transition cursor-pointer ${
                isSel
                  ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)] opacity-100'
                  : selectionMode
                    ? 'bg-[var(--media-control-bg)] border-[var(--media-control-border)] opacity-100'
                    : 'bg-[var(--media-control-bg)] border-[var(--media-control-border)] opacity-0 group-hover/img:opacity-100 focus:opacity-100'
              }`}
              aria-pressed={isSel}
              aria-label={isSel ? `Deselect ${img.filename}` : `Select ${img.filename}`}
              title="Select image (⌘/Ctrl+Click, Shift+Click range)"
            >
              {#if isSel}<Icon name="check" size={12} strokeWidth={2.4} />{/if}
            </button>
          {/if}

          {@render tagsFor(img, true)}
          <div class="pointer-events-none absolute bottom-1.5 right-1.5 opacity-0 group-hover/img:opacity-100 transition font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm bg-black/70 text-white/95">
            {#if img.width && img.height}{img.width}×{img.height} · {/if}{formatBytes(img.size_bytes)}
          </div>
        </div>
      {/each}
    </div>
  {/if}

  <!-- Videos (HTTP Range streaming + selection + drag-out handle) -->
  {#if videos.length > 0}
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
              : 'border-[var(--border-subtle)] bg-black'
          }`}
        >
          {#if onToggleSelectAttachment}
            <button
              type="button"
              onclick={(e) => {
                e.stopPropagation();
                onToggleSelectAttachment(vid);
              }}
              class={`absolute top-2 left-2 z-10 w-[20px] h-[20px] rounded-[5px] border flex items-center justify-center transition cursor-pointer ${
                isSel
                  ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)] opacity-100'
                  : selectionMode
                    ? 'bg-[var(--media-control-bg)] border-[var(--media-control-border)] opacity-100'
                    : 'bg-[var(--media-control-bg)] border-[var(--media-control-border)] opacity-0 group-hover/vid:opacity-100 focus:opacity-100'
              }`}
              aria-pressed={isSel}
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
  {/if}

  {#if videos.length}
    <MediaToolsPrompt missingPreview={videos.some(v => !v.source_offline && (!v.thumb_url || !v.sprite_url))} />
  {/if}

  <!-- Audio Waveform Players -->
  {#if audios.length > 0}
    <div class="mt-2 space-y-2">
      {#each audios as aud, aIdx (aud.id)}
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
            auditionActive={auditionActive && aIdx === 0}
            auditionNonce={auditionActive && aIdx === 0 ? auditionNonce : 0}
            auditionToggleNonce={auditionActive && aIdx === 0 ? auditionToggleNonce : 0}
            onToggleSelect={onToggleSelectAttachment}
            onDownload={onDownloadAttachment}
            {onDragError}
          />
          {@render tagsFor(aud, false)}
        </div>
      {/each}
    </div>
  {/if}

  <!-- Generic Documents / Files -->
  {#if files.length > 0}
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
            if ((e.metaKey || e.ctrlKey) && onToggleSelectAttachment) {
              e.preventDefault();
              onToggleSelectAttachment(f);
              return;
            }
            if (onInspectAttachment) {
              e.stopPropagation();
              onInspectAttachment(f, item);
            }
          }}
          class={`group/file flex items-center gap-2.5 px-2.5 py-2 rounded-lg border transition max-w-md select-none ${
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
              onclick={(e) => {
                e.stopPropagation();
                onToggleSelectAttachment(f);
              }}
              class={`w-[18px] h-[18px] rounded-[5px] border flex items-center justify-center shrink-0 transition cursor-pointer ${
                isSel
                  ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)] opacity-100'
                  : selectionMode
                    ? 'border-[var(--ink-muted)] bg-[var(--bg-canvas)] opacity-100'
                    : 'border-[var(--ink-muted)] bg-[var(--bg-canvas)] opacity-0 group-hover/file:opacity-100 focus:opacity-100'
              }`}
              aria-pressed={isSel}
              aria-label={isSel ? `Deselect ${f.filename}` : `Select ${f.filename}`}
            >
              {#if isSel}<Icon name="check" size={11} strokeWidth={2.3} />{/if}
            </button>
          {/if}

          <FileTypeIcon filename={f.filename} localPath={f.linked_path} size={36} />

          <div class="min-w-0 flex-1">
            <button type="button" data-preview-id={f.id} class="block max-w-full text-xs font-medium text-[var(--ink-primary)] truncate cursor-pointer">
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
  {/if}

  <!-- Cross-channel Item References -->
  {#if collection.length}
    <div class="mt-2 flex flex-wrap gap-2" data-wzyrm-part="shelf-collection">
      {#each collection as entry (entry.key)}
        {@const target = entry.item}
        {@const file = entry.attachment || target.attachments?.[0]}
        {@const files = shelfFiles([entry])}
        {@const original = item.refs?.find((ref) => ref.target_item_id === target.id)?.target ?? target}
        <button type="button" class="flex gap-2 items-center max-w-full px-1.5 py-1 rounded-md hover:bg-[var(--bg-hover)] cursor-grab text-left"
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
  [data-grouped] .card-actions { top: -12px; }
  @media (hover: hover) and (width >= 48rem) {
    [data-grouped]:has(> :global([data-message-body] > .code-block:first-child)) .card-actions { top: -26px; }
  }
  article:hover .card-actions, .card-actions:focus-within, .card-actions.dragging {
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
  .card-actions button:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .card-actions button:focus-visible { outline: 2px solid var(--accent); }
  .card-actions button[aria-pressed="true"] { color: var(--accent); }
  [data-capture-meta] { cursor: grab; }
  .card-actions button[data-move-item-grip] { cursor: grab; touch-action: none; }
  .card-actions button[data-move-item-grip]:active { cursor: grabbing; }
  @media (hover: none), (width < 48rem) {
    [data-grouped] .card-actions { top: 0; }
    article { padding-right: 42px; }
    .card-actions { opacity: 1; pointer-events: auto; border: none; box-shadow: none; background: transparent; }
    .card-actions :is(time, button:not([aria-haspopup])) { display: none; }
    .card-actions button { width: 32px; height: 32px; }
  }
</style>
