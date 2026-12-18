<script lang="ts">
  import { resolveAssetUrl } from '../lib/api';
  import { audioEngine } from '../lib/audioEngine';
  import { channelLabel } from '../lib/channels';
  import { safeExternalLink } from '../lib/externalLink';
  import { formatBytes, formatDuration, formatRelativeDate, formatTimeExact } from '../lib/format';
  import { thumbnailSource } from '../lib/imagePreview';
  import {
    beginNativePointerDrag,
    isTauri,
    setBrowserAttachmentDragData,
    workspaceSelection
  } from '../lib/native';
  import {
    getTopicColorToken,
    type ClassifiedRelated,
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
    onDragError
  }: {
    cell: SemanticGridCell;
    topic: SemanticGridTopic | null;
    token: TopicColorToken;
    related: ClassifiedRelated[];
    mode: SemanticGridMode;
    themeKey: BuiltinThemeId;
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
    onDragError?: (msg: string) => void;
  } = $props();

  const inTauri = isTauri();
  const onShelf = useShelfMembership();
  let mediaFailed = $state('');

  const item = $derived(cell.item);
  const attachments = $derived(item.attachments ?? []);
  const primaryAtt = $derived<Attachment | undefined>(attachments[0]);
  const primaryLink = $derived<LinkEmbed | undefined>(item.links?.[0]);
  const isVisual = $derived(primaryAtt?.kind === 'image' || primaryAtt?.kind === 'video');
  const isAudio = $derived(primaryAtt?.kind === 'audio');
  const isFile = $derived(primaryAtt?.kind === 'file' || primaryAtt?.kind === 'document');
  const previewRaw = $derived(
    primaryAtt && isVisual
      ? (primaryAtt.preview_url || thumbnailSource(primaryAtt) || primaryAtt.content_url)
      : ''
  );
  const previewSrc = $derived(previewRaw && previewRaw !== mediaFailed ? resolveAssetUrl(previewRaw) : '');
  const isOnShelf = $derived(onShelf(item.id, primaryAtt?.id) || onShelf(item.id));
  const audioActive = $derived(!!primaryAtt && $audioEngine.current?.file.id === primaryAtt.id);
  const audioPlaying = $derived(audioActive && $audioEngine.playing);
  const audioDurationSec = $derived(
    audioActive && $audioEngine.duration > 0
      ? $audioEngine.duration
      : (primaryAtt?.duration_ms ?? 0) / 1000
  );
  const preferDominant = $derived(mode === 'color');
  const hasBody = $derived(Boolean(item.body?.trim()));
  const canOpenReader = $derived(
    Boolean(onOpenReader && primaryLink && (primaryLink.article_markdown || primaryLink.article_text))
  );

  function handlePrimaryOpen() {
    if (primaryAtt && isVisual) {
      onOpenLightbox(primaryAtt, item);
      return;
    }
    if (canOpenReader && primaryLink) {
      onOpenReader?.(primaryLink);
      return;
    }
    onInspectItem(item, primaryAtt?.id ?? null);
  }

  function startPointerDrag(e: PointerEvent) {
    if (!inTauri || item._queued || primaryAtt?.source_offline) return;
    const target = primaryAtt ?? item;
    const { files, workspace } = workspaceSelection(target, [], [], item.thread_id);
    if (!files.length && !workspace.entries.length) return;
    beginNativePointerDrag(e, () => files, { workspace, onError: onDragError });
  }

  function startBrowserDrag(e: DragEvent) {
    if (inTauri || item._queued) {
      e.preventDefault();
      return;
    }
    const target = primaryAtt ?? item;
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
      class="sg-act-btn primary"
      onclick={handlePrimaryOpen}
      title={primaryAtt && isVisual ? 'Open in Lightbox (Space)' : canOpenReader ? 'Open Reader' : 'Open Inspector (Space)'}
    >
      <Icon name={primaryAtt && isVisual ? 'fullscreen' : canOpenReader ? 'book-open' : 'info'} size={13} />
      <span>{primaryAtt && isVisual ? 'Lightbox' : canOpenReader ? 'Read' : 'Inspect'}</span>
    </button>

    <button
      type="button"
      class="sg-act-btn"
      onclick={() => onJumpItem(item)}
      title="Jump to item in channel"
    >
      <Icon name="arrow-right" size={13} />
      <span>Jump</span>
    </button>

    <button
      type="button"
      class="sg-act-btn"
      class:on-shelf={isOnShelf}
      onclick={() => onAddToShelf(item, primaryAtt)}
      title="Keep on Shelf (Shift+S)"
    >
      <Icon name={isOnShelf ? 'check' : 'bookmark'} size={13} />
      <span>{isOnShelf ? 'On Shelf' : 'Shelf'}</span>
    </button>

    {#if !item._queued}
      <button
        type="button"
        class="sg-act-btn sg-drag-pill"
        title="Drag to Sidebar channel, Shelf, or desktop"
        draggable={!inTauri}
        onpointerdown={startPointerDrag}
        ondragstart={startBrowserDrag}
      >
        <Icon name="grip" size={13} />
        <span>Drag</span>
      </button>
    {/if}

    {#if primaryAtt && onDownloadAttachment && !primaryAtt.source_offline}
      <button
        type="button"
        class="sg-act-icon"
        aria-label="Download file"
        title={`Download ${primaryAtt.filename}`}
        onclick={() => onDownloadAttachment?.(primaryAtt)}
      >
        <Icon name="download" size={13} />
      </button>
    {/if}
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

    {#if primaryAtt && isVisual}
      <div class="sg-preview-block">
        <button
          type="button"
          class="sg-media-preview-btn"
          onclick={() => onOpenLightbox(primaryAtt, item)}
          title="Open in Lightbox"
        >
          {#if previewSrc}
            <img
              src={previewSrc}
              alt={primaryAtt.filename}
              draggable="false"
              onerror={() => { mediaFailed = previewRaw; }}
            />
          {:else}
            <div class="sg-media-fallback">
              <AssetThumbnail {item} attachment={primaryAtt} size={48} />
              <span>{primaryAtt.filename}</span>
            </div>
          {/if}
          {#if primaryAtt.kind === 'video'}
            <span class="sg-video-tag">
              <Icon name="play" size={11} />
              {#if primaryAtt.duration_ms}
                <span class="font-mono-meta">{formatDuration(primaryAtt.duration_ms)}</span>
              {/if}
            </span>
          {/if}
        </button>
        <div class="sg-media-caption-row font-mono-meta">
          <span class="sg-filename">{primaryAtt.filename}</span>
          <span>
            {#if primaryAtt.width && primaryAtt.height}{primaryAtt.width}×{primaryAtt.height} · {/if}
            {formatBytes(primaryAtt.size_bytes)}
          </span>
        </div>
        {#if attachments.length > 1}
          <div class="sg-extra-atts">
            {#each attachments.slice(1, 5) as extra (extra.id)}
              <button
                type="button"
                class="sg-extra-thumb"
                title={extra.filename}
                onclick={() => {
                  if (extra.kind === 'image' || extra.kind === 'video') onOpenLightbox(extra, item);
                  else onInspectItem(item, extra.id);
                }}
              >
                <AssetThumbnail {item} attachment={extra} size={36} />
              </button>
            {/each}
            {#if attachments.length > 5}
              <span class="sg-extra-more font-mono-meta">+{attachments.length - 5}</span>
            {/if}
          </div>
        {/if}
      </div>
    {:else if primaryAtt && isAudio}
      <div class="sg-audio-card">
        <div class="sg-audio-row">
          <button
            type="button"
            class="sg-play-btn"
            aria-label={audioPlaying ? `Pause ${primaryAtt.filename}` : `Play ${primaryAtt.filename}`}
            disabled={!!primaryAtt.source_offline}
            onclick={() => audioEngine.toggle({ item, file: primaryAtt })}
          >
            <Icon name={audioPlaying ? 'pause' : 'play'} size={14} />
          </button>
          <div class="sg-audio-info">
            <div class="sg-audio-name">{primaryAtt.filename}</div>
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
          duration={audioDurationSec}
          active={audioActive}
          disabled={!!primaryAtt.source_offline}
          onSeek={(sec) => void audioEngine.play({ item, file: primaryAtt }, sec)}
        />
      </div>
    {:else if primaryAtt && isFile}
      <div class="sg-file-card">
        <AssetThumbnail {item} attachment={primaryAtt} size={38} />
        <div class="sg-file-info">
          <div class="sg-file-name">{primaryAtt.filename}</div>
          <div class="sg-file-meta font-mono-meta">
            {primaryAtt.metadata?.friendly_type || primaryAtt.mime_type} · {formatBytes(primaryAtt.size_bytes)}
          </div>
        </div>
        <button
          type="button"
          class="sg-file-open"
          onclick={() => onInspectItem(item, primaryAtt.id)}
          title="Inspect file"
        >
          <Icon name="info" size={14} />
        </button>
      </div>
    {/if}

    {#if primaryLink}
      <div class="sg-link-card">
        <div class="sg-link-head font-mono-meta">
          <Icon name="globe" size={12} />
          <span class="sg-link-domain">{primaryLink.site_name || primaryLink.domain}</span>
          {#if safeExternalLink(primaryLink.url)}
            <a
              href={primaryLink.url}
              target="_blank"
              rel="noopener noreferrer"
              class="sg-link-ext"
              title="Open link"
            >
              <Icon name="external-link" size={12} />
            </a>
          {/if}
        </div>
        {#if primaryLink.title}
          <div class="sg-link-title">{primaryLink.title}</div>
        {/if}
        {#if primaryLink.description}
          <p class="sg-link-desc">{primaryLink.description}</p>
        {/if}
      </div>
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
        <div class="sg-related-head">
          <span>Related items</span>
          <span class="font-mono-meta">{related.length}</span>
        </div>
        <ul class="sg-related-list">
          {#each related as rel (rel.item_id)}
            {@const relToken = getTopicColorToken(
              rel.topic?.color_slot ?? 0,
              themeKey,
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
  }

  .sg-detail-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 10px 14px 8px;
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
  }
  .sg-close-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .sg-detail-actions {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 5px;
    padding: 8px 14px;
    border-bottom: 1px solid var(--border-hairline);
    background: color-mix(in srgb, var(--bg-subtle) 45%, var(--bg-canvas));
    flex: none;
  }

  .sg-act-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 26px;
    padding: 0 8px;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 11.5px;
    font-weight: 500;
    cursor: pointer;
    transition: background-color 100ms ease, color 100ms ease, border-color 100ms ease;
  }
  .sg-act-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
    border-color: var(--border-strong);
  }
  .sg-act-btn.primary {
    background: var(--action-primary-bg);
    color: var(--action-primary-ink);
    border-color: transparent;
  }
  .sg-act-btn.primary:hover {
    background: var(--action-primary-hover);
    color: var(--action-primary-ink);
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
  }
  .sg-act-icon:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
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
    font-size: 16.5px;
    font-weight: 600;
    line-height: 1.3;
    letter-spacing: -0.02em;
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
    max-height: 220px;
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
    max-height: 220px;
    object-fit: cover;
    display: block;
  }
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
    background: rgba(16, 17, 20, 0.78);
    color: #ffffff;
    font-size: 11px;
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
  .sg-extra-atts {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .sg-extra-thumb {
    padding: 0;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-control);
    overflow: hidden;
    cursor: pointer;
  }
  .sg-extra-more {
    font-size: 11px;
    color: var(--ink-muted);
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
    font-size: 12.5px;
    font-weight: 500;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .sg-audio-specs {
    display: flex;
    gap: 8px;
    font-size: 10.5px;
    color: var(--ink-muted);
    margin-top: 1px;
  }

  .sg-file-card {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 9px 10px;
    border-radius: var(--radius-card);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
  }
  .sg-file-info {
    min-width: 0;
    flex: 1;
  }
  .sg-file-name {
    font-size: 12.5px;
    font-weight: 500;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .sg-file-meta {
    font-size: 10.5px;
    color: var(--ink-muted);
    margin-top: 1px;
  }
  .sg-file-open {
    display: grid;
    place-items: center;
    width: 26px;
    height: 26px;
    border-radius: var(--radius-control);
    color: var(--ink-secondary);
    cursor: pointer;
  }
  .sg-file-open:hover {
    background: var(--bg-hover);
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
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sg-link-ext {
    margin-left: auto;
    color: var(--ink-secondary);
    display: grid;
    place-items: center;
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
  .sg-related-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    font-size: 11px;
    font-weight: 600;
    letter-spacing: 0.02em;
    text-transform: uppercase;
    color: var(--ink-muted);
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

  @container semantic-grid (width < 860px) {
    .sg-detail {
      position: absolute;
      inset: 0 0 0 auto;
      width: min(340px, 100%);
      box-shadow: var(--shadow-popover);
    }
  }
</style>
