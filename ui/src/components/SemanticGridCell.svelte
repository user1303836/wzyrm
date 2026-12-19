<script lang="ts">
  import { resolveAssetUrl } from '../lib/api';
  import { channelLabel } from '../lib/channels';
  import { fileExtension, formatDuration, formatRelativeDate } from '../lib/format';
  import { thumbnailSource } from '../lib/imagePreview';
  import {
    beginNativePointerDrag,
    isTauri,
    setBrowserAttachmentDragData,
    workspaceSelection
  } from '../lib/native';
  import {
    generateMiniWaveform,
    generateTextSkeleton,
    resolveTileCopy,
    summarizePostItems,
    type CellBox,
    type LodTier,
    type TopicColorToken
  } from '../lib/semanticGrid';
  import { useShelfMembership } from '../lib/shelfMembership.svelte';
  import type { Attachment, Item, SemanticGridCell } from '../lib/types';
  import Icon from './Icon.svelte';

  let {
    cell,
    box,
    token,
    lod,
    selected,
    dimmed,
    multiSelected,
    affinityScore = 0,
    directDragEnabled = true,
    onSelect,
    onActivate,
    onJump,
    onHover,
    onItemContextMenu,
    onDragError,
    selectedAttachments = [],
    selectedPosts = []
  }: {
    cell: SemanticGridCell;
    box: CellBox;
    token: TopicColorToken;
    lod: LodTier;
    selected: boolean;
    dimmed: boolean;
    multiSelected: boolean;
    affinityScore?: number;
    directDragEnabled?: boolean;
    onSelect: (cell: SemanticGridCell, e: MouseEvent) => void;
    onActivate: (cell: SemanticGridCell) => void;
    onJump?: (cell: SemanticGridCell) => void;
    onHover: (cell: SemanticGridCell | null) => void;
    onItemContextMenu?: (e: MouseEvent, item: Item) => void;
    onDragError?: (msg: string) => void;
    selectedAttachments?: Attachment[];
    selectedPosts?: Item[];
  } = $props();

  const inTauri = isTauri();
  const onShelf = useShelfMembership();

  let thumbFailed = $state('');
  let linkImgFailed = $state('');
  let linkImgIsFavicon = $state(false);

  const attachments = $derived(cell.item.attachments ?? []);
  const primaryAtt = $derived<Attachment | undefined>(attachments[0]);
  const primaryLink = $derived(cell.item.links?.[0]);
  const postSummary = $derived(summarizePostItems(cell.item));
  const tileCopy = $derived(resolveTileCopy(cell, lod));

  const isMediaVisual = $derived(
    (cell.kind === 'image' || cell.kind === 'video') &&
    !!primaryAtt &&
    (primaryAtt.kind === 'image' || primaryAtt.kind === 'video')
  );
  const rawThumb = $derived(primaryAtt ? thumbnailSource(primaryAtt) : '');
  const thumbSrc = $derived(rawThumb && rawThumb !== thumbFailed ? resolveAssetUrl(rawThumb) : '');
  const linkThumbRaw = $derived(
    !isMediaVisual && cell.kind === 'link'
      ? (primaryLink?.image_url || primaryLink?.favicon_url || '')
      : ''
  );
  const linkThumbFromFavicon = $derived(!primaryLink?.image_url && Boolean(primaryLink?.favicon_url));
  const linkThumbSrc = $derived(linkThumbRaw && linkThumbRaw !== linkImgFailed ? resolveAssetUrl(linkThumbRaw) : '');
  const useFaviconFrame = $derived(linkThumbFromFavicon || linkImgIsFavicon);
  const isAudio = $derived(cell.kind === 'audio' || primaryAtt?.kind === 'audio');
  const isOnShelf = $derived(onShelf(cell.item_id, primaryAtt?.id) || onShelf(cell.item_id));

  $effect(() => {
    void linkThumbRaw;
    linkImgIsFavicon = false;
  });

  const skeletonLines = $derived(generateTextSkeleton(cell.item_id + ':' + cell.excerpt, cell.kind));
  const waveBars = $derived(isAudio ? generateMiniWaveform(cell.item_id, primaryAtt?.waveform, lod === 1 ? 18 : 26) : []);

  const audioBpm = $derived(typeof primaryAtt?.metadata?.bpm === 'number' ? Math.round(primaryAtt.metadata.bpm) : null);
  const audioKey = $derived(typeof primaryAtt?.metadata?.key === 'string' ? primaryAtt.metadata.key : '');
  const durationLabel = $derived(primaryAtt?.duration_ms ? formatDuration(primaryAtt.duration_ms) : '');
  const extLabel = $derived(primaryAtt ? fileExtension(primaryAtt.filename) : '');
  const tabCount = $derived.by(() => {
    const meta = (cell.item.metadata ?? {}) as Record<string, unknown>;
    return typeof meta.total_tabs === 'number' ? meta.total_tabs : 0;
  });

  const displayTitle = $derived(tileCopy.title);
  const excerptText = $derived(tileCopy.excerpt);
  const linkDomain = $derived(tileCopy.domain || 'link');
  const linkTitleRedundant = $derived(
    cell.kind === 'link' &&
    Boolean(linkDomain) &&
    displayTitle.trim().toLowerCase() === linkDomain.trim().toLowerCase()
  );
  const visibleTags = $derived((cell.item.tags ?? []).slice(0, 2));
  const multiTooltip = $derived(
    postSummary.detailLabel
      ? `${postSummary.label} (${postSummary.detailLabel})`
      : postSummary.label
  );
  const accessibleLabel = $derived.by(() => {
    const base = cell.full_title || cell.title || cell.kind;
    return postSummary.isMulti ? `${base} (${postSummary.label})` : `${base} (${cell.kind})`;
  });

  function dragTarget() {
    return attachments.length > 1 ? cell.item : (primaryAtt ?? cell.item);
  }

  function startPointerDrag(e: PointerEvent, forceDrag: boolean) {
    if (!inTauri || cell.item._queued) return;
    if (!forceDrag && !directDragEnabled) return;
    if (attachments.length === 1 && primaryAtt?.source_offline) return;
    if (forceDrag) e.stopPropagation();
    const { files, workspace } = workspaceSelection(dragTarget(), selectedAttachments, selectedPosts, cell.item.thread_id);
    if (!files.length && !workspace.entries.length) return;
    beginNativePointerDrag(e, () => files, { workspace, onError: onDragError });
  }

  function startBrowserDrag(e: DragEvent, forceDrag: boolean) {
    if (inTauri || cell.item._queued) {
      e.preventDefault();
      return;
    }
    if (!forceDrag && !directDragEnabled) {
      e.preventDefault();
      return;
    }
    const { files, workspace } = workspaceSelection(dragTarget(), selectedAttachments, selectedPosts, cell.item.thread_id);
    if (!files.length) {
      e.stopPropagation();
      try {
        e.dataTransfer?.setData('text/plain', cell.item.body || cell.full_title || cell.title);
        if (primaryLink?.url) e.dataTransfer?.setData('text/uri-list', primaryLink.url);
      } catch {}
      return;
    }
    setBrowserAttachmentDragData(e, files, workspace);
  }

  function handleLinkImgLoad(e: Event) {
    const img = e.currentTarget as HTMLImageElement | null;
    if (!img) return;
    const w = img.naturalWidth;
    const h = img.naturalHeight;
    if (w > 0 && h > 0 && w <= 72 && h <= 72) {
      linkImgIsFavicon = true;
    }
  }
</script>

<div
  class="sg-cell"
  class:selected
  class:dimmed
  class:multi={multiSelected}
  class:affinity={affinityScore > 0 && !selected}
  class:visual={isMediaVisual && !!thumbSrc}
  class:is-stack={postSummary.isMulti}
  class:is-deep-stack={postSummary.isMulti && postSummary.count >= 3}
  class:lod-1={lod === 1}
  class:lod-2={lod === 2}
  class:lod-3={lod === 3}
  class:code={cell.kind === 'code'}
  data-semantic-cell={cell.item_id}
  data-topic-id={cell.topic_id}
  data-col={cell.col}
  data-row={cell.row}
  data-dimmed={dimmed ? 'true' : 'false'}
  data-selected={selected ? 'true' : 'false'}
  data-multi-count={postSummary.isMulti ? postSummary.count : undefined}
  role="button"
  tabindex={selected ? 0 : -1}
  aria-pressed={selected}
  aria-label={accessibleLabel}
  draggable={!inTauri && directDragEnabled && !cell.item._queued}
  style:left={`${box.x}px`}
  style:top={`${box.y}px`}
  style:width={`${box.width}px`}
  style:height={`${box.height}px`}
  style:--cell-bg={token.surface}
  style:--cell-hover={token.surfaceHover}
  style:--cell-border={token.border}
  style:--cell-contour={token.contourActive}
  style:--cell-swatch={token.swatch}
  style:--cell-ink={token.ink}
  style:--cell-muted={token.inkMuted}
  style:--cell-skel={token.skeleton}
  style:--cell-skel-accent={token.skeletonAccent}
  style:--cell-sel-bg={token.selectedBg}
  style:--cell-sel-ink={token.selectedInk}
  style:--cell-sel-muted={token.selectedMuted}
  style:--cell-sel-skel={token.selectedSkeleton}
  style:--cell-sel-border={token.selectedBorder}
  onclick={(e) => onSelect(cell, e)}
  ondblclick={(e) => { e.stopPropagation(); onActivate(cell); }}
  onmouseenter={() => onHover(cell)}
  onmouseleave={() => onHover(null)}
  onpointerdown={(e) => startPointerDrag(e, false)}
  ondragstart={(e) => startBrowserDrag(e, false)}
  oncontextmenu={(e) => {
    if (onItemContextMenu) {
      e.preventDefault();
      e.stopPropagation();
      onSelect(cell, e);
      onItemContextMenu(e, cell.item);
    }
  }}
  onkeydown={(e) => {
    if (e.key === 'Enter' || e.key === 'j' || e.key === 'J') {
      e.preventDefault();
      e.stopPropagation();
      if (onJump) onJump(cell);
      else onActivate(cell);
    } else if (e.key === ' ') {
      e.preventDefault();
      e.stopPropagation();
      onActivate(cell);
    }
  }}
>
  <div class="sg-cell-body">
    {#if isMediaVisual && thumbSrc}
      <div class="sg-media-frame">
        <img
          src={thumbSrc}
          alt=""
          loading="lazy"
          decoding="async"
          draggable="false"
          onerror={() => { thumbFailed = rawThumb; }}
        />

        {#if cell.kind === 'video'}
          <span class="sg-media-pill">
            <Icon name="play" size={9} />
            {#if durationLabel}<span class="font-mono-meta">{durationLabel}</span>{/if}
          </span>
        {/if}

        <div class="sg-visual-top-right">
          {#if !dimmed && !cell.item._queued}
            <div class="sg-cell-actions sg-actions-visual" data-semantic-quick-action>
              {#if onJump}
                <button
                  type="button"
                  class="sg-quick-btn"
                  data-semantic-quick-jump
                  title="Jump to post (Enter)"
                  aria-label="Jump to post"
                  onpointerdown={(e) => e.stopPropagation()}
                  onclick={(e) => { e.stopPropagation(); onJump(cell); }}
                >
                  <Icon name="arrow-right" size={10} />
                </button>
              {/if}
              <span
                class="sg-quick-btn sg-drag-grip"
                data-semantic-drag-handle
                role="presentation"
                title="Drag to channel, Shelf, or desktop"
                draggable={!inTauri}
                onpointerdown={(e) => startPointerDrag(e, true)}
                ondragstart={(e) => startBrowserDrag(e, true)}
                onclick={(e) => e.stopPropagation()}
              >
                <Icon name="grip" size={10} />
              </span>
            </div>
          {/if}

          {#if isOnShelf}
            <span class="sg-shelf-dot" title="On Shelf" aria-label="On Shelf">
              <Icon name="bookmark" size={9} />
            </span>
          {/if}

          {#if postSummary.isMulti}
            <span
              class="sg-multi-badge sg-multi-badge-visual"
              data-semantic-multi-badge
              title={multiTooltip}
              aria-label={multiTooltip}
            >
              <Icon name={postSummary.icon} size={10} />
              <span class="font-mono-meta">{postSummary.count}</span>
            </span>
          {/if}
        </div>

        {#if (lod >= 2 || selected) && tileCopy.showMediaCaption}
          {@const showDims = primaryAtt?.width && primaryAtt?.height && (lod === 3 || !displayTitle)}
          {#if displayTitle || showDims}
            <div class="sg-media-caption">
              {#if displayTitle}
                <span class="sg-media-title">{displayTitle}</span>
              {:else if showDims}
                <span class="sg-media-title font-mono-meta">{primaryAtt.width}×{primaryAtt.height}</span>
              {/if}
              {#if displayTitle && lod === 3 && primaryAtt?.width && primaryAtt?.height}
                <span class="sg-media-meta font-mono-meta">{primaryAtt.width}×{primaryAtt.height}</span>
              {/if}
            </div>
          {/if}
        {/if}
      </div>
    {:else if isAudio}
      <div class="sg-card-inner">
        <div class="sg-head">
          <span class="sg-kind-badge" aria-hidden="true">
            <Icon name="waveform" size={10} />
          </span>
          <span class="sg-title">{displayTitle}</span>
          {#if postSummary.isMulti}
            <span
              class="sg-multi-badge sg-multi-badge-card"
              data-semantic-multi-badge
              title={multiTooltip}
              aria-label={multiTooltip}
            >
              <Icon name={postSummary.icon} size={9} />
              <span class="font-mono-meta">{postSummary.count}</span>
            </span>
          {:else if durationLabel}
            <span class="sg-badge-mono font-mono-meta">{durationLabel}</span>
          {/if}
        </div>
        <div class="sg-wave" aria-hidden="true">
          <svg viewBox={`0 0 ${waveBars.length * 4} 28`} preserveAspectRatio="none">
            {#each waveBars as amp, idx}
              {@const h = Math.max(3, Math.round(amp * 24))}
              <rect
                x={idx * 4 + 0.7}
                y={(28 - h) / 2}
                width="2.4"
                height={h}
                rx="1"
              />
            {/each}
          </svg>
        </div>
        {#if lod >= 2}
          <div class="sg-audio-meta">
            {#if audioBpm}<span class="font-mono-meta">{audioBpm} BPM</span>{/if}
            {#if audioKey}<span class="font-mono-meta">{audioKey}</span>{/if}
            {#if postSummary.isMulti && durationLabel}
              <span class="font-mono-meta">{durationLabel}</span>
            {/if}
            {#if !audioBpm && !audioKey && primaryAtt?.filename}
              <span class="sg-truncate">{primaryAtt.filename}</span>
            {/if}
          </div>
        {/if}
        {#if lod === 3 && excerptText}
          <p class="sg-excerpt">{excerptText}</p>
        {/if}
      </div>
    {:else if cell.kind === 'link' && linkThumbSrc && lod >= 2}
      <div class="sg-card-inner sg-link-card">
        <div class="sg-head">
          <span class="sg-kind-badge" aria-hidden="true"><Icon name="link" size={10} /></span>
          <span class="sg-domain font-mono-meta">{linkDomain}</span>
          {#if postSummary.isMulti}
            <span
              class="sg-multi-badge sg-multi-badge-card"
              data-semantic-multi-badge
              title={multiTooltip}
              aria-label={multiTooltip}
            >
              <Icon name={postSummary.icon} size={9} />
              <span class="font-mono-meta">{postSummary.count}</span>
            </span>
          {/if}
        </div>
        <div class="sg-link-body" class:favicon-layout={useFaviconFrame}>
          <span class="sg-link-thumb-frame" class:is-favicon={useFaviconFrame}>
            <img
              class="sg-link-thumb"
              src={linkThumbSrc}
              alt=""
              loading="lazy"
              decoding="async"
              draggable="false"
              onload={handleLinkImgLoad}
              onerror={() => { linkImgFailed = linkThumbRaw; }}
            />
          </span>
          <div class="sg-link-copy">
            {#if !linkTitleRedundant}
              <div class="sg-title sg-title-multi">{displayTitle}</div>
            {/if}
            {#if (lod === 3 || linkTitleRedundant) && excerptText}
              <p class="sg-excerpt">{excerptText}</p>
            {:else if linkTitleRedundant && primaryLink?.url}
              <p class="sg-excerpt font-mono-meta">{primaryLink.url.replace(/^https?:\/\/(www\.)?/i, '')}</p>
            {/if}
          </div>
        </div>
      </div>
    {:else}
      <div class="sg-card-inner">
        <div class="sg-head">
          {#if cell.kind === 'link'}
            <span class="sg-kind-badge" aria-hidden="true"><Icon name="link" size={10} /></span>
          {:else if cell.kind === 'file'}
            <span class="sg-ext-pill font-mono-meta">{extLabel}</span>
          {:else if cell.kind === 'tab_dump'}
            <span class="sg-kind-badge" aria-hidden="true"><Icon name="app-window" size={10} /></span>
          {:else if cell.kind === 'image' || cell.kind === 'video'}
            <span class="sg-kind-badge" aria-hidden="true">
              <Icon name={cell.kind === 'video' ? 'video' : 'image'} size={10} />
            </span>
          {/if}
          <span class="sg-title" class:sg-title-wrap={lod >= 2 && !excerptText && cell.kind !== 'tab_dump'}>{displayTitle}</span>
          {#if postSummary.isMulti}
            <span
              class="sg-multi-badge sg-multi-badge-card"
              data-semantic-multi-badge
              title={multiTooltip}
              aria-label={multiTooltip}
            >
              <Icon name={postSummary.icon} size={9} />
              <span class="font-mono-meta">{postSummary.count}</span>
            </span>
          {:else if cell.kind === 'tab_dump' && tabCount > 0}
            <span class="sg-badge-mono font-mono-meta">{tabCount}</span>
          {/if}
        </div>

        {#if lod === 1}
          <div class="sg-skeleton" aria-hidden="true">
            {#each skeletonLines as line}
              <span
                class="sg-skel-line"
                class:accent={line.accent}
                style:width={`${line.width}%`}
                style:margin-left={`${line.indent}%`}
              ></span>
            {/each}
          </div>
        {:else}
          {#if excerptText}
            <p class="sg-excerpt" class:mono-code={cell.kind === 'code'}>{excerptText}</p>
          {:else if primaryLink?.domain && !linkTitleRedundant}
            <p class="sg-excerpt font-mono-meta">{linkDomain}</p>
          {:else if primaryAtt?.filename}
            <p class="sg-excerpt font-mono-meta">{primaryAtt.filename}</p>
          {/if}

          {#if lod === 3}
            <div class="sg-foot">
              {#if cell.item.channel_slug}
                <span class="sg-foot-meta font-mono-meta">{channelLabel(cell.item.channel_slug)}</span>
              {/if}
              {#each visibleTags as tag}
                <span class="sg-foot-tag font-mono-meta">#{tag.name}</span>
              {/each}
              <span class="sg-foot-time font-mono-meta">{formatRelativeDate(cell.item.created_at)}</span>
            </div>
          {/if}
        {/if}
      </div>
    {/if}

    {#if !(isMediaVisual && thumbSrc)}
      <div class="sg-card-corner" data-semantic-quick-action>
        {#if isOnShelf}
          <span class="sg-shelf-dot" title="On Shelf" aria-label="On Shelf">
            <Icon name="bookmark" size={9} />
          </span>
        {/if}
        {#if !dimmed && !cell.item._queued}
          <div class="sg-cell-actions">
            {#if onJump}
              <button
                type="button"
                class="sg-quick-btn"
                data-semantic-quick-jump
                title="Jump to post (Enter)"
                aria-label="Jump to post"
                onpointerdown={(e) => e.stopPropagation()}
                onclick={(e) => { e.stopPropagation(); onJump(cell); }}
              >
                <Icon name="arrow-right" size={10} />
              </button>
            {/if}
            <span
              class="sg-quick-btn sg-drag-grip"
              data-semantic-drag-handle
              role="presentation"
              title="Drag to channel, Shelf, or desktop"
              draggable={!inTauri}
              onpointerdown={(e) => startPointerDrag(e, true)}
              ondragstart={(e) => startBrowserDrag(e, true)}
              onclick={(e) => e.stopPropagation()}
            >
              <Icon name="grip" size={10} />
            </span>
          </div>
        {/if}
      </div>
    {/if}
  </div>
</div>

<style>
  .sg-cell {
    position: absolute;
    border-radius: 7px;
    background: var(--cell-bg);
    border: 1px solid var(--cell-border);
    color: var(--cell-ink);
    overflow: visible;
    isolation: isolate;
    cursor: pointer;
    user-select: none;
    transition:
      background-color 110ms ease,
      border-color 110ms ease,
      box-shadow 130ms ease,
      opacity 140ms ease,
      filter 140ms ease;
    will-change: opacity;
  }

  .sg-cell-body {
    position: relative;
    z-index: 1;
    width: 100%;
    height: 100%;
    border-radius: 6px;
    overflow: hidden;
    background: inherit;
  }

  /* Subtle archival stacked-card back-edges for multi-item posts */
  .sg-cell.is-stack::before {
    content: "";
    position: absolute;
    inset: 3px -3px -3px 3px;
    border-radius: 7px;
    background: color-mix(in srgb, var(--cell-bg) 78%, var(--bg-subtle));
    border: 1px solid color-mix(in srgb, var(--cell-contour) 58%, var(--cell-border));
    z-index: 0;
    pointer-events: none;
    transition: border-color 110ms ease, background-color 110ms ease;
  }
  .sg-cell.is-deep-stack::after {
    content: "";
    position: absolute;
    inset: 5px -5px -5px 5px;
    border-radius: 7px;
    background: color-mix(in srgb, var(--cell-bg) 56%, var(--bg-canvas));
    border: 1px solid color-mix(in srgb, var(--cell-contour) 36%, var(--cell-border));
    z-index: -1;
    pointer-events: none;
  }
  .sg-cell.is-stack:hover::before,
  .sg-cell.is-stack.selected::before {
    border-color: var(--cell-contour);
  }

  .sg-cell:hover:not(.selected) {
    background: var(--cell-hover);
    border-color: var(--cell-contour);
    z-index: 3;
  }

  .sg-cell:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
    z-index: 7;
  }

  .sg-cell.affinity {
    box-shadow: 0 0 0 1.5px var(--cell-contour);
    border-color: var(--cell-contour);
    z-index: 4;
  }

  .sg-cell.multi:not(.selected) {
    box-shadow: 0 0 0 2px var(--accent);
    z-index: 4;
  }

  .sg-cell.selected {
    background: var(--cell-sel-bg);
    color: var(--cell-sel-ink);
    border-color: var(--accent);
    box-shadow: 0 0 0 1.5px var(--accent), var(--shadow-toolbar);
    z-index: 6;
  }

  .sg-cell.dimmed {
    opacity: 0.22;
    filter: saturate(0.25);
  }
  .sg-cell.dimmed:hover {
    opacity: 0.56;
    filter: saturate(0.75);
  }

  .sg-card-inner {
    height: 100%;
    padding: 9px 10px;
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
  }

  .lod-2 .sg-card-inner {
    padding: 9px 11px;
    gap: 5px;
  }

  .lod-3 .sg-card-inner {
    padding: 10px 11px;
    gap: 5px;
  }

  .sg-head {
    display: flex;
    align-items: flex-start;
    gap: 5px;
    min-width: 0;
    flex: none;
  }

  .sg-kind-badge {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    color: var(--cell-swatch);
    margin-top: 1px;
    flex: none;
  }
  .selected .sg-kind-badge {
    color: var(--cell-sel-border);
  }

  .sg-ext-pill {
    font-size: 8.5px;
    line-height: 1;
    padding: 2px 4px;
    border-radius: 3px;
    background: color-mix(in srgb, var(--cell-swatch) 16%, transparent);
    color: var(--cell-ink);
    font-weight: 600;
    letter-spacing: 0.03em;
    flex: none;
  }
  .selected .sg-ext-pill {
    background: color-mix(in srgb, var(--cell-sel-border) 20%, transparent);
    color: var(--cell-sel-ink);
  }

  .sg-title {
    font-size: 11.5px;
    font-weight: 600;
    line-height: 1.25;
    letter-spacing: -0.01em;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
    flex: 1 1 auto;
  }
  .code .sg-title {
    font-family: var(--font-mono);
    font-size: 10.5px;
  }
  .lod-2 .sg-title {
    font-size: 11px;
  }
  .lod-3 .sg-title {
    font-size: 10.5px;
  }
  .sg-title-multi {
    white-space: normal;
    display: -webkit-box;
    -webkit-line-clamp: 3;
    line-clamp: 3;
    -webkit-box-orient: vertical;
  }
  .sg-title-wrap {
    white-space: normal;
    display: -webkit-box;
    -webkit-line-clamp: 4;
    line-clamp: 4;
    -webkit-box-orient: vertical;
    line-height: 1.35;
  }

  .sg-badge-mono {
    font-size: 9px;
    line-height: 1;
    color: var(--cell-muted);
    font-variant-numeric: tabular-nums;
    flex: none;
  }
  .selected .sg-badge-mono {
    color: var(--cell-sel-muted);
  }

  /* Compact vector multi-item count + type badge */
  .sg-multi-badge {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    height: 16px;
    padding: 0 5px;
    border-radius: 4px;
    font-size: 9px;
    font-weight: 600;
    line-height: 1;
    font-variant-numeric: tabular-nums;
    flex: none;
    pointer-events: none;
  }
  .sg-multi-badge-card {
    background: color-mix(in srgb, var(--cell-swatch) 18%, var(--bg-canvas));
    color: var(--cell-ink);
    border: 1px solid color-mix(in srgb, var(--cell-swatch) 34%, transparent);
  }
  .selected .sg-multi-badge-card {
    background: color-mix(in srgb, var(--accent) 18%, var(--cell-sel-bg));
    color: var(--cell-sel-ink);
    border-color: color-mix(in srgb, var(--accent) 44%, transparent);
  }
  .sg-multi-badge-visual {
    background: color-mix(in srgb, var(--bg-media) 80%, transparent);
    color: var(--media-light);
    border: 1px solid color-mix(in srgb, var(--media-light) 18%, transparent);
  }

  .sg-skeleton {
    display: flex;
    flex-direction: column;
    gap: 5px;
    margin-top: 4px;
    flex: 1;
    min-height: 0;
    overflow: hidden;
  }

  .sg-skel-line {
    display: block;
    height: 3.5px;
    border-radius: 99px;
    background: var(--cell-skel);
    flex: none;
  }
  .sg-skel-line.accent {
    background: var(--cell-skel-accent);
  }
  .selected .sg-skel-line {
    background: var(--cell-sel-skel);
  }
  .selected .sg-skel-line.accent {
    background: var(--cell-sel-border);
  }

  .sg-excerpt {
    margin: 0;
    font-size: 9.5px;
    line-height: 1.38;
    color: var(--cell-muted);
    overflow: hidden;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 4;
    line-clamp: 4;
    overflow-wrap: anywhere;
  }
  .lod-3 .sg-excerpt {
    font-size: 8.5px;
    line-height: 1.4;
    -webkit-line-clamp: 6;
    line-clamp: 6;
  }
  .sg-excerpt.mono-code {
    font-family: var(--font-mono);
    font-size: 8.5px;
    line-height: 1.38;
  }
  .selected .sg-excerpt {
    color: var(--cell-sel-muted);
  }

  .sg-foot {
    margin-top: auto;
    display: flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
    padding-top: 3px;
    border-top: 1px solid color-mix(in srgb, var(--cell-border) 70%, transparent);
    font-size: 7.5px;
    color: var(--cell-muted);
  }
  .selected .sg-foot {
    border-top-color: color-mix(in srgb, var(--cell-sel-ink) 16%, transparent);
    color: var(--cell-sel-muted);
  }
  .sg-foot-meta,
  .sg-foot-tag {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .sg-foot-tag {
    opacity: 0.85;
  }
  .sg-foot-time {
    margin-left: auto;
    white-space: nowrap;
    flex: none;
    opacity: 0.78;
  }

  /* Visual image/video cell framed cleanly inside archival cluster mat */
  .sg-cell.visual .sg-cell-body {
    padding: 3px;
  }
  .sg-media-frame {
    position: relative;
    width: 100%;
    height: 100%;
    border-radius: 4.5px;
    overflow: hidden;
    background: var(--bg-media);
  }
  .sg-media-frame::after {
    content: "";
    position: absolute;
    inset: 0;
    border-radius: inherit;
    box-shadow: inset 0 0 0 1px var(--thumbnail-edge);
    pointer-events: none;
  }
  .sg-media-frame img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .sg-media-pill {
    position: absolute;
    top: 5px;
    left: 5px;
    display: inline-flex;
    align-items: center;
    gap: 3px;
    padding: 2px 5px;
    border-radius: 4px;
    background: color-mix(in srgb, var(--bg-media) 78%, transparent);
    color: var(--media-light);
    font-size: 9px;
    line-height: 1;
  }
  .sg-visual-top-right {
    position: absolute;
    top: 5px;
    right: 5px;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    z-index: 2;
  }
  .sg-media-caption {
    position: absolute;
    inset: auto 0 0 0;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    padding: 12px 7px 5px;
    background: linear-gradient(
      to top,
      color-mix(in srgb, var(--bg-media) 84%, transparent),
      transparent
    );
    color: var(--media-light);
    pointer-events: none;
  }
  .sg-media-title {
    font-size: 9.5px;
    font-weight: 500;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
  }
  .sg-media-meta {
    font-size: 8px;
    opacity: 0.86;
    flex: none;
  }

  /* Audio cell waveform */
  .sg-wave {
    width: 100%;
    height: 34px;
    margin-top: auto;
    margin-bottom: auto;
    color: var(--cell-swatch);
    opacity: 0.88;
  }
  .selected .sg-wave {
    color: var(--cell-sel-border);
    opacity: 1;
  }
  .sg-wave svg {
    display: block;
    width: 100%;
    height: 100%;
  }
  .sg-wave rect {
    fill: currentColor;
  }
  .sg-audio-meta {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 8.5px;
    color: var(--cell-muted);
    min-width: 0;
  }
  .selected .sg-audio-meta {
    color: var(--cell-sel-muted);
  }
  .sg-truncate {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
  }

  /* Link card with crisp thumbnail / favicon handling */
  .sg-domain {
    font-size: 8.5px;
    color: var(--cell-muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
    flex: 1 1 auto;
  }
  .selected .sg-domain {
    color: var(--cell-sel-muted);
  }
  .sg-link-body {
    display: flex;
    align-items: flex-start;
    gap: 7px;
    min-height: 0;
    flex: 1;
    overflow: hidden;
  }
  .sg-link-thumb-frame {
    position: relative;
    width: 38px;
    height: 38px;
    border-radius: 5px;
    overflow: hidden;
    flex: none;
    background: var(--bg-subtle);
    border: 1px solid var(--thumbnail-edge);
    display: grid;
    place-items: center;
  }
  .sg-link-thumb-frame.is-favicon {
    width: 24px;
    height: 24px;
    padding: 4px;
    background: var(--favicon-mat);
  }
  .sg-link-thumb {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .sg-link-thumb-frame.is-favicon .sg-link-thumb {
    object-fit: contain;
  }
  .sg-link-copy {
    min-width: 0;
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: 3px;
  }

  /* Corner indicators & non-overlapping hover/selected quick actions */
  .sg-card-corner {
    position: absolute;
    bottom: 5px;
    right: 5px;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    z-index: 2;
  }
  .lod-3 .sg-card-corner {
    bottom: 24px;
    right: 6px;
  }

  .sg-shelf-dot {
    display: grid;
    place-items: center;
    width: 16px;
    height: 16px;
    border-radius: 4px;
    background: var(--action-primary-bg);
    color: var(--action-primary-ink);
    pointer-events: none;
  }

  .sg-cell-actions {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    padding: 1px;
    border-radius: 5px;
    background: color-mix(in srgb, var(--bg-elevated) 92%, transparent);
    border: 1px solid var(--border-subtle);
    opacity: 0;
    pointer-events: none;
    transition: opacity 110ms ease;
  }
  .sg-actions-visual {
    background: color-mix(in srgb, var(--bg-media) 80%, transparent);
    border-color: color-mix(in srgb, var(--media-light) 18%, transparent);
  }
  .sg-cell:hover .sg-cell-actions,
  .sg-cell.selected .sg-cell-actions,
  .sg-cell-actions:focus-within {
    opacity: 1;
    pointer-events: auto;
  }

  .sg-quick-btn {
    display: grid;
    place-items: center;
    width: 16px;
    height: 16px;
    border-radius: 3.5px;
    color: var(--ink-secondary);
    cursor: pointer;
    transition: background-color 100ms ease, color 100ms ease;
  }
  .sg-quick-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }
  .sg-actions-visual .sg-quick-btn {
    color: var(--media-light);
  }
  .sg-actions-visual .sg-quick-btn:hover {
    background: color-mix(in srgb, var(--media-light) 18%, transparent);
    color: var(--media-light);
  }
  .sg-drag-grip {
    cursor: grab;
  }
  .sg-drag-grip:active {
    cursor: grabbing;
  }
</style>
