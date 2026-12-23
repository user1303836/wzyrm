<script lang="ts">
  import { resolveAssetUrl } from '../lib/api';
  import { audioEngine } from '../lib/audioEngine';
  import { channelLabel } from '../lib/channels';
  import { safeExternalLink } from '../lib/externalLink';
  import { formatBytes, formatDuration, formatRelativeDate, formatTimeExact } from '../lib/format';
  import { isSvgImage, thumbnailSource } from '../lib/imagePreview';
  import {
    beginNativePointerDrag,
    isTauri,
    setBrowserAttachmentDragData,
    workspaceSelection
  } from '../lib/native';
  import {
    getTopicColorToken,
    summarizePostItems,
    type ClassifiedRelated,
    type ResolvedSemanticGridPalette,
    type TopicColorToken
  } from '../lib/semanticGrid';
  import { useShelfMembership } from '../lib/shelfMembership.svelte';
  import type { BuiltinThemeId } from '../lib/theme';
  import type {
    Attachment,
    Item,
    LinkEmbed,
    SemanticGridCell,
    SemanticGridMode,
    SemanticGridTopic
  } from '../lib/types';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import AudioWave from './AudioWave.svelte';
  import Icon from './Icon.svelte';
  import RichText from './RichText.svelte';
  import TagLabel from './TagLabel.svelte';

  let {
    cell,
    topic,
    token,
    related,
    mode,
    themeKey,
    palette,
    onClose,
    onSelectTopic,
    onSelectRelated,
    onHoverRelated,
    onOpenLightbox,
    onOpenReader,
    onInspectItem,
    onJumpItem,
    onJumpChannel,
    onClickTag,
    onAddToShelf,
    onDownloadAttachment,
    onAttachmentContextMenu,
    onDragError
  }: {
    cell: SemanticGridCell;
    topic: SemanticGridTopic | null;
    token: TopicColorToken;
    related: ClassifiedRelated[];
    mode: SemanticGridMode;
    themeKey: BuiltinThemeId;
    palette?: ResolvedSemanticGridPalette;
    onClose: () => void;
    onSelectTopic: (topicId: string) => void;
    onSelectRelated: (rel: ClassifiedRelated) => void;
    onHoverRelated?: (itemId: string | null) => void;
    onOpenLightbox: (att: Attachment, item: Item) => void;
    onOpenReader?: (link: LinkEmbed) => void;
    onInspectItem: (item: Item, attachmentId?: string | null) => void;
    onJumpItem: (item: Item) => void;
    onJumpChannel: (slug: string) => void;
    onClickTag?: (tag: string) => void;
    onAddToShelf: (item: Item, att?: Attachment) => void;
    onDownloadAttachment?: (att: Attachment) => void;
    onAttachmentContextMenu?: (e: MouseEvent, att: Attachment, item: Item) => void;
    onDragError?: (msg: string) => void;
  } = $props();

  const inTauri = isTauri();
  const onShelf = useShelfMembership();
  let mediaFailed = $state('');
  let activeVisualId = $state<string | null>(null);

  const item = $derived(cell.item);
  const attachments = $derived(item.attachments ?? []);
  const links = $derived(item.links ?? []);
  const primaryAtt = $derived<Attachment | undefined>(attachments[0]);
  const primaryLink = $derived<LinkEmbed | undefined>(links[0]);
  const postSummary = $derived(summarizePostItems(item));

  const visualAttachments = $derived(
    attachments.filter((a) => a.kind === 'image' || a.kind === 'video')
  );
  const allVisual = $derived(
    attachments.length > 0 && visualAttachments.length === attachments.length
  );
  const activeVisual = $derived<Attachment | undefined>(
    (activeVisualId ? visualAttachments.find((a) => a.id === activeVisualId) : undefined) ??
    visualAttachments[0]
  );
  const activeVisualIndex = $derived(
    activeVisual ? visualAttachments.findIndex((a) => a.id === activeVisual.id) : -1
  );

  const itemId = $derived(item.id);
  $effect(() => {
    void itemId;
    activeVisualId = null;
    mediaFailed = '';
  });

  const isPrimaryVisual = $derived(Boolean(activeVisual));
  const previewRaw = $derived(
    activeVisual
      ? (activeVisual.preview_url || thumbnailSource(activeVisual) || activeVisual.content_url)
      : ''
  );
  const previewSrc = $derived(previewRaw && previewRaw !== mediaFailed ? resolveAssetUrl(previewRaw) : '');
  const isOnShelf = $derived(onShelf(item.id, primaryAtt?.id) || onShelf(item.id));
  const preferDominant = $derived(mode === 'color');
  const hasBody = $derived(Boolean(item.body?.trim()));
  const canOpenReader = $derived(
    Boolean(onOpenReader && primaryLink && (primaryLink.article_markdown || primaryLink.article_text))
  );
  const downloadableAtt = $derived(
    (activeVisual && !activeVisual.source_offline ? activeVisual : undefined) ??
    attachments.find((a) => !a.source_offline)
  );

  function handleSecondaryOpen() {
    if (activeVisual) {
      onOpenLightbox(activeVisual, item);
      return;
    }
    if (canOpenReader && primaryLink) {
      onOpenReader?.(primaryLink);
      return;
    }
    onInspectItem(item, primaryAtt?.id ?? null);
  }

  function dragTarget() {
    return attachments.length > 1 ? item : (primaryAtt ?? item);
  }

  function startPointerDrag(e: PointerEvent, specificAtt?: Attachment) {
    if (!inTauri || item._queued) return;
    const target = specificAtt ?? dragTarget();
    if ('source_offline' in target && target.source_offline) return;
    const { files, workspace } = workspaceSelection(target, [], [], item.thread_id);
    if (!files.length && !workspace.entries.length) return;
    beginNativePointerDrag(e, () => files, { workspace, onError: onDragError });
  }

  function startBrowserDrag(e: DragEvent, specificAtt?: Attachment) {
    if (inTauri || item._queued) {
      e.preventDefault();
      return;
    }
    const target = specificAtt ?? dragTarget();
    const { files, workspace } = workspaceSelection(target, [], [], item.thread_id);
    if (!files.length) {
      e.stopPropagation();
      try {
        e.dataTransfer?.setData('text/plain', item.body || cell.full_title || cell.title);
        if (primaryLink?.url) e.dataTransfer?.setData('text/uri-list', primaryLink.url);
      } catch {}
      return;
    }
    setBrowserAttachmentDragData(e, files, workspace);
  }

  function audioDurationFor(att: Attachment): number {
    if ($audioEngine.current?.file.id === att.id && $audioEngine.duration > 0) {
      return $audioEngine.duration;
    }
    return (att.duration_ms ?? 0) / 1000;
  }

  function openAttachment(att: Attachment) {
    if (att.kind === 'image' || att.kind === 'video') {
      activeVisualId = att.id;
      onOpenLightbox(att, item);
      return;
    }
    if (att.kind === 'audio') {
      if (!att.source_offline) void audioEngine.toggle({ item, file: att });
      return;
    }
    onInspectItem(item, att.id);
  }
</script>

<aside
  class="sg-detail"
  data-semantic-detail
  data-wzyrm-part="semantic-grid-detail"
  aria-label="Selected item details"
>
  <header class="sg-detail-header">
    {#if topic}
      <button
        type="button"
        class="sg-detail-topic"
        style:--topic-swatch={token.swatch}
        title={`Focus "${topic.label}" cluster`}
        onclick={() => onSelectTopic(topic.id)}
      >
        <span class="sg-detail-swatch" aria-hidden="true"></span>
        <span class="sg-detail-topic-name">{topic.label}</span>
      </button>
    {:else}
      <span class="sg-detail-topic-static">{cell.kind}</span>
    {/if}

    <button
      type="button"
      class="sg-close-btn"
      aria-label="Close detail card"
      title="Close (Esc)"
      onclick={onClose}
    >
      <Icon name="x" size={14} />
    </button>
  </header>

  <div class="sg-detail-actions" role="toolbar" aria-label="Item actions">
    <button
      type="button"
      class="sg-jump-primary"
      data-semantic-jump
      onclick={() => onJumpItem(item)}
      title="Jump to post in channel (Enter or J)"
    >
      <span class="sg-jump-primary-label">
        <Icon name="arrow-right" size={14} />
        <span>Jump to post</span>
        {#if item.channel_slug}
          <span class="sg-jump-channel font-mono-meta">{channelLabel(item.channel_slug)}</span>
        {/if}
      </span>
      <kbd class="sg-jump-kbd" aria-hidden="true">Enter</kbd>
    </button>

    <div class="sg-secondary-actions">
      <button
        type="button"
        class="sg-act-btn"
        onclick={handleSecondaryOpen}
        title={isPrimaryVisual ? 'Open in Lightbox (Space)' : canOpenReader ? 'Open Reader (Space)' : 'Open Inspector (Space)'}
      >
        <Icon name={isPrimaryVisual ? 'fullscreen' : canOpenReader ? 'book-open' : 'info'} size={13} />
        <span>{isPrimaryVisual ? 'Lightbox' : canOpenReader ? 'Read' : 'Inspect'}</span>
      </button>

      <button
        type="button"
        class="sg-act-btn"
        class:on-shelf={isOnShelf}
        onclick={() => onAddToShelf(item, attachments.length === 1 ? primaryAtt : undefined)}
        title="Keep on Shelf (Shift+S)"
      >
        <Icon name={isOnShelf ? 'check' : 'bookmark'} size={13} />
        <span>{isOnShelf ? 'On Shelf' : 'Shelf'}</span>
      </button>

      {#if !item._queued}
        <button
          type="button"
          class="sg-act-btn sg-drag-pill"
          title={attachments.length > 1 ? `Drag all ${attachments.length} files to channel, Shelf, or desktop` : 'Drag to channel, Shelf, or desktop'}
          draggable={!inTauri}
          onpointerdown={(e) => startPointerDrag(e)}
          ondragstart={(e) => startBrowserDrag(e)}
        >
          <Icon name="grip" size={13} />
          <span>Drag</span>
        </button>
      {/if}

      {#if downloadableAtt && onDownloadAttachment}
        <button
          type="button"
          class="sg-act-icon"
          aria-label={`Download ${downloadableAtt.filename}`}
          title={`Download ${downloadableAtt.filename}`}
          onclick={() => onDownloadAttachment?.(downloadableAtt)}
        >
          <Icon name="download" size={13} />
        </button>
      {/if}
    </div>
  </div>

  <div class="sg-detail-scroll">
    <div class="sg-detail-head-block">
      <h2 class="sg-detail-title">{cell.full_title || cell.title}</h2>
      <div class="sg-detail-meta font-mono-meta">
        <time datetime={item.created_at} title={formatTimeExact(item.created_at)}>
          {formatRelativeDate(item.created_at)}
        </time>
        {#if item.channel_slug}
          <span class="sg-meta-sep" aria-hidden="true">/</span>
          <button
            type="button"
            class="sg-meta-link"
            onclick={() => onJumpChannel(item.channel_slug!)}
          >
            {channelLabel(item.channel_slug)}
          </button>
        {/if}
        {#if item.source_device}
          <span class="sg-meta-sep" aria-hidden="true">/</span>
          <span>{item.source_device}</span>
        {/if}
        {#if postSummary.isMulti}
          <span class="sg-meta-sep" aria-hidden="true">/</span>
          <span class="sg-meta-count">
            <Icon name={postSummary.icon} size={11} />
            <span>{postSummary.label}</span>
          </span>
        {/if}
      </div>

      {#if item.tags?.length}
        <div class="sg-detail-tags">
          {#each item.tags as tag (tag.id || tag.name)}
            {#if onClickTag}
              <button type="button" class="sg-tag-chip" onclick={() => onClickTag?.(tag.name)}>
                <TagLabel name={tag.name} />
              </button>
            {:else}
              <span class="sg-tag-chip"><TagLabel name={tag.name} /></span>
            {/if}
          {/each}
        </div>
      {/if}
    </div>

    {#if activeVisual}
      <div class="sg-preview-block" role="group" aria-label={activeVisual.filename} data-semantic-detail-hero
        oncontextmenu={e => onAttachmentContextMenu?.(e, activeVisual, item)}>
        <button
          type="button"
          class="sg-media-preview-btn"
          onclick={() => onOpenLightbox(activeVisual, item)}
          title={`Open ${activeVisual.filename} in Lightbox`}
        >
          {#if previewSrc}
            <img
              src={previewSrc}
              class:svg-mat={isSvgImage(activeVisual)}
              alt={activeVisual.filename}
              draggable="false"
              onerror={() => { mediaFailed = previewRaw; }}
            />
          {:else}
            <div class="sg-media-fallback">
              <AssetThumbnail {item} attachment={activeVisual} size={48} />
              <span>{activeVisual.filename}</span>
            </div>
          {/if}
          {#if activeVisual.kind === 'video'}
            <span class="sg-video-tag">
              <Icon name="play" size={11} />
              {#if activeVisual.duration_ms}
                <span class="font-mono-meta">{formatDuration(activeVisual.duration_ms)}</span>
              {/if}
            </span>
          {/if}
          {#if visualAttachments.length > 1 && activeVisualIndex >= 0}
            <span class="sg-hero-counter font-mono-meta">
              {activeVisualIndex + 1} / {visualAttachments.length}
            </span>
          {/if}
        </button>
        <div class="sg-media-caption-row font-mono-meta">
          <span class="sg-filename" title={activeVisual.filename}>{activeVisual.filename}</span>
          <span>
            {#if activeVisual.width && activeVisual.height}{activeVisual.width}×{activeVisual.height} · {/if}
            {formatBytes(activeVisual.size_bytes)}
          </span>
        </div>
      </div>
    {/if}

    {#if attachments.length > 1 && allVisual}
      <section class="sg-items-section" data-semantic-detail-items aria-label="Items in this post">
        <div class="sg-section-head">
          <span>Items in this post</span>
          <span class="font-mono-meta">{attachments.length}</span>
        </div>
        <div class="sg-visual-gallery">
          {#each attachments as att, idx (att.id)}
            {@const isCurrent = activeVisual?.id === att.id}
            <button
              type="button"
              class="sg-gallery-tile"
              class:active={isCurrent}
              data-semantic-detail-att={att.id}
              oncontextmenu={e => onAttachmentContextMenu?.(e, att, item)}
              title={`${att.filename}${att.width && att.height ? ` (${att.width}×${att.height})` : ''} — click to preview`}
              draggable={!inTauri && !item._queued}
              onpointerdown={(e) => {
                if (inTauri) startPointerDrag(e, att);
              }}
              ondragstart={(e) => startBrowserDrag(e, att)}
              onclick={() => openAttachment(att)}
            >
              <AssetThumbnail {item} attachment={att} fill size={88} />
              {#if att.kind === 'video'}
                <span class="sg-gallery-kind" aria-hidden="true">
                  <Icon name="play" size={9} />
                </span>
              {/if}
              <span class="sg-gallery-idx font-mono-meta">{idx + 1}</span>
            </button>
          {/each}
        </div>
      </section>
    {:else if attachments.length === 1 && primaryAtt?.kind === 'audio'}
      {@const isAct = $audioEngine.current?.file.id === primaryAtt.id}
      {@const isPlay = isAct && $audioEngine.playing}
      <div class="sg-audio-card" role="group" aria-label={primaryAtt.filename} data-semantic-detail-att={primaryAtt.id}
        oncontextmenu={e => onAttachmentContextMenu?.(e, primaryAtt, item)}>
        <div class="sg-audio-row">
          <button
            type="button"
            class="sg-play-btn"
            aria-label={isPlay ? `Pause ${primaryAtt.filename}` : `Play ${primaryAtt.filename}`}
            disabled={!!primaryAtt.source_offline}
            onclick={() => audioEngine.toggle({ item, file: primaryAtt })}
          >
            <Icon name={isPlay ? 'pause' : 'play'} size={14} />
          </button>
          <div class="sg-audio-info">
            <div class="sg-audio-name" title={primaryAtt.filename}>{primaryAtt.filename}</div>
            <div class="sg-audio-specs font-mono-meta">
              {#if primaryAtt.duration_ms}<span>{formatDuration(primaryAtt.duration_ms)}</span>{/if}
              {#if typeof primaryAtt.metadata?.bpm === 'number'}<span>{Math.round(primaryAtt.metadata.bpm)} BPM</span>{/if}
              {#if typeof primaryAtt.metadata?.key === 'string'}<span>{primaryAtt.metadata.key}</span>{/if}
              <span>{formatBytes(primaryAtt.size_bytes)}</span>
            </div>
          </div>
        </div>
        <AudioWave
          peaks={primaryAtt.waveform}
          name={primaryAtt.filename}
          duration={audioDurationFor(primaryAtt)}
          active={isAct}
          disabled={!!primaryAtt.source_offline}
          onSeek={(sec) => void audioEngine.play({ item, file: primaryAtt }, sec)}
        />
      </div>
    {:else if attachments.length === 1 && (primaryAtt?.kind === 'file' || primaryAtt?.kind === 'document')}
      <div class="sg-file-card" role="group" aria-label={primaryAtt.filename} data-semantic-detail-att={primaryAtt.id}
        oncontextmenu={e => onAttachmentContextMenu?.(e, primaryAtt, item)}>
        <AssetThumbnail {item} attachment={primaryAtt} size={38} />
        <div class="sg-file-info">
          <div class="sg-file-name" title={primaryAtt.filename}>{primaryAtt.filename}</div>
          <div class="sg-file-meta font-mono-meta">
            {primaryAtt.metadata?.friendly_type || primaryAtt.mime_type} · {formatBytes(primaryAtt.size_bytes)}
          </div>
        </div>
        <button
          type="button"
          class="sg-file-open"
          onclick={() => onInspectItem(item, primaryAtt.id)}
          title="Inspect file"
          aria-label={`Inspect ${primaryAtt.filename}`}
        >
          <Icon name="info" size={14} />
        </button>
      </div>
    {:else if attachments.length > 1}
      <section class="sg-items-section" data-semantic-detail-items aria-label="Items in this post">
        <div class="sg-section-head">
          <span>Items in this post</span>
          <span class="font-mono-meta">{attachments.length}</span>
        </div>
        <div class="sg-att-list">
          {#each attachments as att (att.id)}
            {#if att.kind === 'audio'}
              {@const isAct = $audioEngine.current?.file.id === att.id}
              {@const isPlay = isAct && $audioEngine.playing}
              <div class="sg-audio-card compact" role="group" aria-label={att.filename} data-semantic-detail-att={att.id}
                oncontextmenu={e => onAttachmentContextMenu?.(e, att, item)}>
                <div class="sg-audio-row">
                  <button
                    type="button"
                    class="sg-play-btn compact"
                    aria-label={isPlay ? `Pause ${att.filename}` : `Play ${att.filename}`}
                    disabled={!!att.source_offline}
                    onclick={() => audioEngine.toggle({ item, file: att })}
                  >
                    <Icon name={isPlay ? 'pause' : 'play'} size={13} />
                  </button>
                  <div class="sg-audio-info">
                    <div class="sg-audio-name" title={att.filename}>{att.filename}</div>
                    <div class="sg-audio-specs font-mono-meta">
                      {#if att.duration_ms}<span>{formatDuration(att.duration_ms)}</span>{/if}
                      {#if typeof att.metadata?.bpm === 'number'}<span>{Math.round(att.metadata.bpm)} BPM</span>{/if}
                      {#if typeof att.metadata?.key === 'string'}<span>{att.metadata.key}</span>{/if}
                      <span>{formatBytes(att.size_bytes)}</span>
                    </div>
                  </div>
                  {#if onDownloadAttachment && !att.source_offline}
                    <button
                      type="button"
                      class="sg-file-open"
                      title={`Download ${att.filename}`}
                      aria-label={`Download ${att.filename}`}
                      onclick={() => onDownloadAttachment?.(att)}
                    >
                      <Icon name="download" size={13} />
                    </button>
                  {/if}
                </div>
                <AudioWave
                  peaks={att.waveform}
                  name={att.filename}
                  duration={audioDurationFor(att)}
                  active={isAct}
                  disabled={!!att.source_offline}
                  onSeek={(sec) => void audioEngine.play({ item, file: att }, sec)}
                />
              </div>
            {:else if att.kind === 'image' || att.kind === 'video'}
              <div class="sg-file-card clickable" role="group" aria-label={att.filename} data-semantic-detail-att={att.id}
                oncontextmenu={e => onAttachmentContextMenu?.(e, att, item)}>
                <button
                  type="button"
                  class="sg-att-row-main"
                  onclick={() => openAttachment(att)}
                  title={`Open ${att.filename} in Lightbox`}
                >
                  <AssetThumbnail {item} attachment={att} size={36} />
                  <div class="sg-file-info">
                    <div class="sg-file-name">{att.filename}</div>
                    <div class="sg-file-meta font-mono-meta">
                      {#if att.width && att.height}{att.width}×{att.height} · {/if}
                      {formatBytes(att.size_bytes)}
                    </div>
                  </div>
                </button>
                {#if onDownloadAttachment && !att.source_offline}
                  <button
                    type="button"
                    class="sg-file-open"
                    title={`Download ${att.filename}`}
                    aria-label={`Download ${att.filename}`}
                    onclick={() => onDownloadAttachment?.(att)}
                  >
                    <Icon name="download" size={13} />
                  </button>
                {/if}
              </div>
            {:else}
              <div class="sg-file-card clickable" role="group" aria-label={att.filename} data-semantic-detail-att={att.id}
                oncontextmenu={e => onAttachmentContextMenu?.(e, att, item)}>
                <button
                  type="button"
                  class="sg-att-row-main"
                  onclick={() => onInspectItem(item, att.id)}
                  title={`Inspect ${att.filename}`}
                >
                  <AssetThumbnail {item} attachment={att} size={36} />
                  <div class="sg-file-info">
                    <div class="sg-file-name">{att.filename}</div>
                    <div class="sg-file-meta font-mono-meta">
                      {att.metadata?.friendly_type || att.mime_type} · {formatBytes(att.size_bytes)}
                    </div>
                  </div>
                </button>
                {#if onDownloadAttachment && !att.source_offline}
                  <button
                    type="button"
                    class="sg-file-open"
                    title={`Download ${att.filename}`}
                    aria-label={`Download ${att.filename}`}
                    onclick={() => onDownloadAttachment?.(att)}
                  >
                    <Icon name="download" size={13} />
                  </button>
                {/if}
              </div>
            {/if}
          {/each}
        </div>
      </section>
    {/if}

    {#if links.length > 0}
      {#each links as link (link.id || link.url)}
        <div class="sg-link-card" data-semantic-detail-link>
          <div class="sg-link-head font-mono-meta">
            <Icon name="globe" size={12} />
            <span class="sg-link-domain">{link.site_name || link.domain}</span>
            <div class="sg-link-actions">
              {#if onOpenReader && (link.article_markdown || link.article_text)}
                <button
                  type="button"
                  class="sg-link-ext"
                  title="Open in Reader"
                  aria-label="Open in Reader"
                  onclick={() => onOpenReader?.(link)}
                >
                  <Icon name="book-open" size={12} />
                </button>
              {/if}
              {#if safeExternalLink(link.url)}
                <a
                  href={link.url}
                  target="_blank"
                  rel="noopener noreferrer"
                  class="sg-link-ext"
                  title="Open link"
                  aria-label="Open link in browser"
                >
                  <Icon name="external-link" size={12} />
                </a>
              {/if}
            </div>
          </div>
          {#if link.title}
            <div class="sg-link-title">{link.title}</div>
          {/if}
          {#if link.description}
            <p class="sg-link-desc">{link.description}</p>
          {/if}
        </div>
      {/each}
    {/if}

    {#if hasBody}
      <div class="sg-body-block">
        <RichText
          body={item.body}
          itemId={item.id}
          {onClickTag}
          {onJumpChannel}
        />
      </div>
    {/if}

    {#if related.length > 0}
      <section class="sg-related-section" aria-label="Related items">
        <div class="sg-section-head">
          <span>Related items</span>
          <span class="font-mono-meta">{related.length}</span>
        </div>
        <ul class="sg-related-list">
          {#each related as rel (rel.item_id)}
            {@const relToken = getTopicColorToken(
              rel.topic?.color_slot ?? 0,
              palette ?? themeKey,
              rel.targetCell?.dominant_color ?? rel.topic?.dominant_color,
              preferDominant
            )}
            <li>
              <button
                type="button"
                class="sg-related-row"
                class:outside={rel.outsideFilter}
                data-semantic-related={rel.item_id}
                onmouseenter={() => onHoverRelated?.(rel.item_id)}
                onmouseleave={() => onHoverRelated?.(null)}
                onfocus={() => onHoverRelated?.(rel.item_id)}
                onblur={() => onHoverRelated?.(null)}
                onclick={() => onSelectRelated(rel)}
              >
                <span class="sg-rel-swatch" style:background={relToken.swatch} aria-hidden="true"></span>
                <span class="sg-rel-title">{rel.title}</span>
                {#if rel.outsideFilter}
                  <span class="sg-rel-outside">
                    <span>Outside filters</span>
                    <Icon name="external-link" size={11} />
                  </span>
                {:else}
                  <span class="sg-rel-arrow" aria-hidden="true">
                    <Icon name="arrow-right" size={12} />
                  </span>
                {/if}
              </button>
            </li>
          {/each}
        </ul>
      </section>
    {/if}
  </div>
</aside>

<style>
  .sg-detail {
    width: 336px;
    max-width: 100%;
    height: 100%;
    flex: none;
    display: flex;
    flex-direction: column;
    min-height: 0;
    background: var(--bg-canvas);
    border-left: 1px solid var(--border-hairline);
    color: var(--ink-primary);
    z-index: 20;
    animation: sgDetailIn 130ms cubic-bezier(0.2, 0.9, 0.25, 1);
  }

  @keyframes sgDetailIn {
    from {
      opacity: 0.72;
      transform: translateX(8px);
    }
    to {
      opacity: 1;
      transform: translateX(0);
    }
  }

  .sg-detail-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 9px 14px 8px;
    border-bottom: 1px solid var(--border-hairline);
    flex: none;
  }

  .sg-detail-topic {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    min-width: 0;
    padding: 3px 7px 3px 5px;
    margin-left: -5px;
    border-radius: var(--radius-control);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
    cursor: pointer;
    transition: background-color 100ms ease, color 100ms ease;
  }
  .sg-detail-topic:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }
  .sg-detail-topic-static {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-muted);
    text-transform: capitalize;
  }
  .sg-detail-swatch {
    width: 8px;
    height: 8px;
    border-radius: 2px;
    background: var(--topic-swatch, var(--ink-muted));
    flex: none;
  }
  .sg-detail-topic-name {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .sg-close-btn {
    display: grid;
    place-items: center;
    width: 24px;
    height: 24px;
    border-radius: var(--radius-control);
    color: var(--ink-muted);
    cursor: pointer;
    flex: none;
    transition: background-color 100ms ease, color 100ms ease;
  }
  .sg-close-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .sg-detail-actions {
    display: flex;
    flex-direction: column;
    gap: 7px;
    padding: 10px 14px;
    border-bottom: 1px solid var(--border-hairline);
    background: color-mix(in srgb, var(--bg-subtle) 48%, var(--bg-canvas));
    flex: none;
  }

  .sg-jump-primary {
    width: 100%;
    height: 32px;
    padding: 0 10px;
    border-radius: var(--radius-control);
    border: 1px solid transparent;
    background: var(--accent);
    color: var(--accent-fg);
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    font-size: 12.5px;
    font-weight: 600;
    letter-spacing: -0.01em;
    cursor: pointer;
    transition: background-color 110ms ease, opacity 110ms ease;
  }
  .sg-jump-primary:hover {
    background: var(--accent-hover);
  }
  .sg-jump-primary-label {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .sg-jump-channel {
    font-size: 11px;
    font-weight: 500;
    opacity: 0.82;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .sg-jump-kbd {
    flex: none;
    padding: 1px 5px;
    border-radius: 4px;
    background: color-mix(in srgb, var(--accent-fg) 15%, transparent) !important;
    color: var(--accent-fg) !important;
    box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--accent-fg) 28%, transparent) !important;
    font-size: 10px;
    line-height: 15px;
  }

  .sg-secondary-actions {
    display: flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
  }

  .sg-act-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 5px;
    height: 26px;
    padding: 0 8px;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 11.5px;
    font-weight: 500;
    white-space: nowrap;
    cursor: pointer;
    transition: background-color 100ms ease, color 100ms ease, border-color 100ms ease;
  }
  .sg-act-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
    border-color: var(--border-strong);
  }
  .sg-act-btn.on-shelf {
    background: var(--accent-soft);
    color: var(--accent);
    border-color: var(--accent-border);
  }
  .sg-drag-pill {
    cursor: grab;
    user-select: none;
  }
  .sg-drag-pill:active {
    cursor: grabbing;
  }
  .sg-act-icon {
    display: grid;
    place-items: center;
    width: 26px;
    height: 26px;
    margin-left: auto;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    cursor: pointer;
    flex: none;
    transition: background-color 100ms ease, color 100ms ease, border-color 100ms ease;
  }
  .sg-act-icon:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
    border-color: var(--border-strong);
  }

  .sg-detail-scroll {
    flex: 1 1 auto;
    min-height: 0;
    overflow-y: auto;
    padding: 14px;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }

  .sg-detail-head-block {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .sg-detail-title {
    margin: 0;
    font-size: 15.5px;
    font-weight: 600;
    line-height: 1.32;
    letter-spacing: -0.018em;
    color: var(--ink-primary);
    overflow-wrap: anywhere;
  }
  .sg-detail-meta {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 5px;
    font-size: 11px;
    color: var(--ink-muted);
  }
  .sg-meta-sep {
    opacity: 0.45;
  }
  .sg-meta-link {
    color: var(--ink-secondary);
    cursor: pointer;
  }
  .sg-meta-link:hover {
    color: var(--accent);
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  .sg-meta-count {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--ink-secondary);
  }

  .sg-detail-tags {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    margin-top: 2px;
  }
  .sg-tag-chip {
    display: inline-flex;
    align-items: center;
    padding: 1px 6px;
    border-radius: 4px;
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    color: var(--ink-secondary);
    font-size: 11px;
    font-family: var(--font-mono);
  }
  button.sg-tag-chip {
    cursor: pointer;
    transition: background-color 100ms ease, color 100ms ease;
  }
  button.sg-tag-chip:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .sg-preview-block {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .sg-media-preview-btn {
    position: relative;
    width: 100%;
    max-height: 210px;
    border-radius: var(--radius-card);
    overflow: hidden;
    background: var(--bg-media);
    border: 1px solid var(--border-hairline);
    cursor: zoom-in;
    padding: 0;
    display: block;
  }
  .sg-media-preview-btn img {
    width: 100%;
    max-height: 210px;
    display: block;
  }
  .sg-media-preview-btn img:not(.svg-mat) { object-fit: cover; }
  .sg-media-fallback {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 8px;
    padding: 24px 12px;
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    font-size: 12px;
  }
  .sg-video-tag {
    position: absolute;
    bottom: 8px;
    left: 8px;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 3px 7px;
    border-radius: 5px;
    background: color-mix(in srgb, var(--bg-media) 82%, transparent);
    color: var(--media-light);
    font-size: 11px;
  }
  .sg-hero-counter {
    position: absolute;
    top: 8px;
    right: 8px;
    padding: 2px 6px;
    border-radius: 4px;
    background: color-mix(in srgb, var(--bg-media) 80%, transparent);
    color: var(--media-light);
    font-size: 10.5px;
    line-height: 1.3;
  }
  .sg-media-caption-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    font-size: 10.5px;
    color: var(--ink-muted);
  }
  .sg-filename {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  /* Multi-item gallery & complete attachment list */
  .sg-items-section {
    display: flex;
    flex-direction: column;
    gap: 7px;
  }
  .sg-section-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 11.5px;
    font-weight: 500;
    letter-spacing: 0.005em;
    color: var(--ink-muted);
  }
  .sg-visual-gallery {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 6px;
  }
  .sg-gallery-tile {
    position: relative;
    aspect-ratio: 4 / 3;
    padding: 0;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-subtle);
    overflow: hidden;
    cursor: pointer;
    transition: border-color 110ms ease, box-shadow 110ms ease;
  }
  .sg-gallery-tile:hover {
    border-color: var(--border-strong);
  }
  .sg-gallery-tile.active {
    border-color: var(--accent);
    box-shadow: 0 0 0 1px var(--accent);
  }
  .sg-gallery-idx {
    position: absolute;
    bottom: 4px;
    right: 4px;
    padding: 1px 4px;
    border-radius: 3px;
    background: color-mix(in srgb, var(--bg-media) 78%, transparent);
    color: var(--media-light);
    font-size: 9.5px;
    line-height: 1.25;
    pointer-events: none;
  }
  .sg-gallery-kind {
    position: absolute;
    top: 4px;
    left: 4px;
    display: grid;
    place-items: center;
    width: 16px;
    height: 16px;
    border-radius: 4px;
    background: color-mix(in srgb, var(--bg-media) 78%, transparent);
    color: var(--media-light);
    pointer-events: none;
  }

  .sg-att-list {
    display: flex;
    flex-direction: column;
    gap: 7px;
  }

  .sg-audio-card {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 10px 11px;
    border-radius: var(--radius-card);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
  }
  .sg-audio-card.compact {
    gap: 6px;
    padding: 8px 10px;
  }
  .sg-audio-row {
    display: flex;
    align-items: center;
    gap: 9px;
    min-width: 0;
  }
  .sg-play-btn {
    display: grid;
    place-items: center;
    width: 30px;
    height: 30px;
    border-radius: 999px;
    background: var(--action-primary-bg);
    color: var(--action-primary-ink);
    cursor: pointer;
    flex: none;
    transition: background-color 100ms ease;
  }
  .sg-play-btn.compact {
    width: 26px;
    height: 26px;
  }
  .sg-play-btn:hover:enabled {
    background: var(--action-primary-hover);
  }
  .sg-play-btn:disabled {
    opacity: 0.45;
    cursor: default;
  }
  .sg-audio-info {
    min-width: 0;
    flex: 1;
  }
  .sg-audio-name {
    font-size: 12px;
    font-weight: 500;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .sg-audio-specs {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    font-size: 10.5px;
    color: var(--ink-muted);
    margin-top: 1px;
  }

  .sg-file-card {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 9px;
    border-radius: var(--radius-card);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    transition: border-color 100ms ease, background-color 100ms ease;
  }
  .sg-file-card.clickable:hover {
    background: var(--bg-hover);
    border-color: var(--border-subtle);
  }
  .sg-att-row-main {
    display: flex;
    align-items: center;
    gap: 9px;
    min-width: 0;
    flex: 1 1 auto;
    padding: 0;
    text-align: left;
    color: inherit;
    cursor: pointer;
  }
  .sg-file-info {
    min-width: 0;
    flex: 1;
  }
  .sg-file-name {
    font-size: 12px;
    font-weight: 500;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .sg-file-meta {
    font-size: 10.5px;
    color: var(--ink-muted);
    margin-top: 1px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .sg-file-open {
    display: grid;
    place-items: center;
    width: 26px;
    height: 26px;
    border-radius: var(--radius-control);
    color: var(--ink-secondary);
    cursor: pointer;
    flex: none;
    transition: background-color 100ms ease, color 100ms ease;
  }
  .sg-file-open:hover {
    background: var(--bg-canvas);
    color: var(--ink-primary);
  }

  .sg-link-card {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 10px 11px;
    border-radius: var(--radius-card);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
  }
  .sg-link-head {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 11px;
    color: var(--ink-muted);
  }
  .sg-link-domain {
    min-width: 0;
    flex: 1 1 auto;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sg-link-actions {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex: none;
  }
  .sg-link-ext {
    color: var(--ink-secondary);
    display: grid;
    place-items: center;
    cursor: pointer;
    transition: color 100ms ease;
  }
  .sg-link-ext:hover {
    color: var(--accent);
  }
  .sg-link-title {
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink-primary);
    line-height: 1.35;
  }
  .sg-link-desc {
    margin: 0;
    font-size: 12px;
    color: var(--ink-secondary);
    line-height: 1.45;
  }

  .sg-body-block {
    min-width: 0;
  }

  .sg-related-section {
    padding-top: 12px;
    border-top: 1px solid var(--border-hairline);
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .sg-related-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .sg-related-row {
    width: 100%;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 7px 8px;
    border-radius: var(--radius-control);
    border: 1px solid transparent;
    background: transparent;
    color: var(--ink-primary);
    font-size: 12.5px;
    text-align: left;
    cursor: pointer;
    transition: background-color 100ms ease, border-color 100ms ease;
  }
  .sg-related-row:hover {
    background: var(--bg-hover);
    border-color: var(--border-hairline);
  }
  .sg-rel-swatch {
    width: 7px;
    height: 7px;
    border-radius: 2px;
    flex: none;
  }
  .sg-rel-title {
    min-width: 0;
    flex: 1 1 auto;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .sg-rel-arrow {
    color: var(--ink-muted);
    display: inline-flex;
    flex: none;
  }
  .sg-related-row:hover .sg-rel-arrow {
    color: var(--ink-primary);
  }
  .sg-rel-outside {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 6px;
    border-radius: 999px;
    background: var(--bg-subtle);
    border: 1px solid var(--border-subtle);
    color: var(--ink-secondary);
    font-size: 10.5px;
    white-space: nowrap;
    flex: none;
  }

  :is(button, a):focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 1px;
  }

  @container semantic-grid (width < 560px) {
    .sg-detail {
      position: absolute;
      inset: 0 0 0 auto;
      width: min(340px, 100%);
      box-shadow: var(--shadow-popover);
    }
  }
</style>
