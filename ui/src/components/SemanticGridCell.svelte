<script lang="ts">
  import { tabDumpCount } from '../lib/tabResume';
  import { resolveAssetUrl } from '../lib/api';
  import { channelLabel } from '../lib/channels';
  import { fileExtension, formatDuration, formatRelativeDate } from '../lib/format';
  import { isSvgImage, largeImage, thumbnailSource } from '../lib/imagePreview';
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
  let highResFailed = $state('');
  let highResLoadedSrc = $state('');
  let linkImgFailed = $state('');
  let linkImgIsFavicon = $state(false);

  const sizeTier = $derived<'compact' | 'medium' | 'expanded'>(
    box.width >= 260 ? 'expanded' : box.width >= 165 ? 'medium' : 'compact'
  );
  const kindIconSize = $derived(sizeTier === 'expanded' ? 14 : sizeTier === 'medium' ? 12 : 10);
  const badgeIconSize = $derived(sizeTier === 'expanded' ? 11 : 10);
  const quickIconSize = $derived(sizeTier === 'expanded' ? 12 : 10);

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

  // Upgrade to higher-resolution display preview when zoomed in so images stay razor-sharp.
  const wantsHighRes = $derived(
    isMediaVisual &&
    primaryAtt?.kind === 'image' &&
    !primaryAtt.source_offline &&
    Math.max(box.width, box.height) >= 200
  );
  const highResRaw = $derived.by(() => {
    if (!wantsHighRes || !primaryAtt) return '';
    if (primaryAtt.preview_url && primaryAtt.preview_url !== rawThumb) return primaryAtt.preview_url;
    if (!largeImage(primaryAtt) && primaryAtt.content_url && primaryAtt.content_url !== rawThumb) {
      return primaryAtt.content_url;
    }
    return '';
  });
  const highResSrc = $derived(
    highResRaw && highResRaw !== highResFailed ? resolveAssetUrl(highResRaw) : ''
  );
  const highResReady = $derived(Boolean(highResSrc) && highResLoadedSrc === highResSrc);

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
  const tiny = $derived(box.width < 68 || box.height < 44);
  const videoBadge = $derived(cell.kind === 'video' && (!postSummary.isMulti || box.width >= 122));
  const showShelf = $derived(isOnShelf && box.width >= (videoBadge || postSummary.isMulti ? 100 : 68));

  $effect(() => {
    void linkThumbRaw;
    linkImgIsFavicon = false;
  });

  const skeletonLines = $derived(generateTextSkeleton(cell.item_id + ':' + cell.excerpt, cell.kind));
  const waveBars = $derived(
    isAudio
      ? generateMiniWaveform(cell.item_id, primaryAtt?.waveform, sizeTier === 'expanded' ? 36 : lod === 1 ? 18 : 26)
      : []
  );

  const audioBpm = $derived(typeof primaryAtt?.metadata?.bpm === 'number' ? Math.round(primaryAtt.metadata.bpm) : null);
  const audioKey = $derived(typeof primaryAtt?.metadata?.key === 'string' ? primaryAtt.metadata.key : '');
  const durationLabel = $derived(primaryAtt?.duration_ms ? formatDuration(primaryAtt.duration_ms) : '');
  const extLabel = $derived(primaryAtt ? fileExtension(primaryAtt.filename) : '');
  const tabCount = $derived(cell.kind === 'tab_dump' ? tabDumpCount(cell.item) : null);

  const displayTitle = $derived(tileCopy.title);
  const excerptText = $derived(tileCopy.excerpt);
  const linkDomain = $derived(tileCopy.domain || 'link');
  const linkTitleRedundant = $derived(
    cell.kind === 'link' &&
    Boolean(linkDomain) &&
    displayTitle.trim().toLowerCase() === linkDomain.trim().toLowerCase()
  );
  const visibleTags = $derived((cell.item.tags ?? []).slice(0, sizeTier === 'expanded' ? 3 : 2));
  const multiTooltip = $derived(
    postSummary.detailLabel
      ? `${postSummary.label} (${postSummary.detailLabel})`
      : postSummary.label
  );
  const accessibleLabel = $derived.by(() => {
    const base = cell.full_title || cell.title || cell.kind;
    return postSummary.isMulti ? `${base} (${postSummary.label})` : `${base} (${cell.kind})`;
  });
  const showQuickActions = $derived(
    !dimmed && !cell.item._queued && box.height >= 72 &&
    box.width >= (videoBadge ? 128 + (showShelf ? 22 : 0) + (postSummary.isMulti ? 40 : 0) : 104)
  );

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
  class:tiny
  class:sz-compact={sizeTier === 'compact'}
  class:sz-medium={sizeTier === 'medium'}
  class:sz-expanded={sizeTier === 'expanded'}
  class:code={cell.kind === 'code'}
  data-wzyrm-part="semantic-cell"
  data-semantic-cell={cell.item_id}
  data-topic-id={cell.topic_id}
  data-col={cell.col}
  data-row={cell.row}
  data-dimmed={dimmed ? 'true' : 'false'}
  data-selected={selected ? 'true' : 'false'}
  data-multi-count={postSummary.isMulti ? postSummary.count : undefined}
  data-hires-active={highResReady ? 'true' : undefined}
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
    if (e.target !== e.currentTarget || e.defaultPrevented) return;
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
          class="sg-media-base"
          class:svg-mat={isSvgImage(primaryAtt)}
          src={thumbSrc}
          alt=""
          loading="lazy"
          decoding="async"
          draggable="false"
          onerror={() => { thumbFailed = rawThumb; }}
        />
        {#if highResSrc}
          <img
            class="sg-media-hires"
            class:svg-mat={isSvgImage(primaryAtt)}
            class:ready={highResReady}
            src={highResSrc}
            alt=""
            decoding="async"
            draggable="false"
            onload={() => { highResLoadedSrc = highResSrc; }}
            onerror={() => { highResFailed = highResRaw; }}
          />
        {/if}

        {#if videoBadge}
          <span class="sg-media-pill">
            {#if !tiny || !durationLabel || durationLabel.length > 5}<Icon name="play" size={badgeIconSize} />{/if}
            {#if durationLabel && (!tiny || durationLabel.length <= 5)}<span class="font-mono-meta">{durationLabel}</span>{/if}
          </span>
        {/if}

        <div class="sg-visual-top-right">
          {#if showQuickActions}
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
                  <Icon name="arrow-right" size={quickIconSize} />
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
                <Icon name="grip" size={quickIconSize} />
              </span>
            </div>
          {/if}

          {@render shelfMarker()}

          {#if postSummary.isMulti}
            <span
              class="sg-multi-badge sg-multi-badge-visual"
              data-semantic-multi-badge
              title={multiTooltip}
              aria-label={multiTooltip}
            >
              {#if !tiny}<Icon name={postSummary.icon} size={badgeIconSize} />{/if}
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
            <Icon name="waveform" size={kindIconSize} />
          </span>
          <span class="sg-title">{displayTitle}</span>
          {@render shelfMarker()}
          {#if postSummary.isMulti}
            <span
              class="sg-multi-badge sg-multi-badge-card"
              data-semantic-multi-badge
              title={multiTooltip}
              aria-label={multiTooltip}
            >
              <Icon name={postSummary.icon} size={badgeIconSize - 1} />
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
          <span class="sg-kind-badge" aria-hidden="true"><Icon name="link" size={kindIconSize} /></span>
          <span class="sg-domain font-mono-meta">{linkDomain}</span>
          {@render shelfMarker()}
          {#if postSummary.isMulti}
            <span
              class="sg-multi-badge sg-multi-badge-card"
              data-semantic-multi-badge
              title={multiTooltip}
              aria-label={multiTooltip}
            >
              <Icon name={postSummary.icon} size={badgeIconSize - 1} />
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
        <div class="sg-head" class:file-stack={cell.kind === 'file' && postSummary.isMulti}>
          {#if cell.kind === 'link'}
            <span class="sg-kind-badge" aria-hidden="true"><Icon name="link" size={kindIconSize} /></span>
          {:else if cell.kind === 'file'}
            <span class="sg-ext-pill font-mono-meta">{extLabel}</span>
          {:else if cell.kind === 'tab_dump'}
            <span class="sg-kind-badge" aria-hidden="true"><Icon name="app-window" size={kindIconSize} /></span>
          {:else if cell.kind === 'image' || cell.kind === 'video'}
            <span class="sg-kind-badge" aria-hidden="true">
              <Icon name={cell.kind === 'video' ? 'video' : 'image'} size={kindIconSize} />
            </span>
          {/if}
          <span class="sg-title" class:sg-title-wrap={lod >= 2 && !excerptText && cell.kind !== 'tab_dump'}>{displayTitle}</span>
          {@render shelfMarker()}
          {#if postSummary.isMulti}
            <span
              class="sg-multi-badge sg-multi-badge-card"
              data-semantic-multi-badge
              title={multiTooltip}
              aria-label={multiTooltip}
            >
              <Icon name={postSummary.icon} size={badgeIconSize - 1} />
              <span class="font-mono-meta">{postSummary.count}</span>
            </span>
          {:else if tabCount && typeof cell.item.metadata?.total_tabs === 'number'}
            <span class="sg-badge-mono font-mono-meta" title={tabCount.label}>{tabCount.compact}</span>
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
        {#if showQuickActions}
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
                <Icon name="arrow-right" size={quickIconSize} />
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
              <Icon name="grip" size={quickIconSize} />
            </span>
          </div>
        {/if}
      </div>
    {/if}
  </div>
  {#if selected}
    <span class="sg-selected-ring" aria-hidden="true"></span>
  {/if}
</div>

{#snippet shelfMarker()}
  {#if showShelf}
    <span class="sg-shelf-dot" title="On Shelf" aria-label="On Shelf">
      <Icon name="bookmark" size={badgeIconSize - 1} />
    </span>
  {/if}
{/snippet}

<style>
  .sg-cell {
    --card-radius: max(0px, calc(var(--sg-cell-radius, var(--radius-card)) - 1px));
    --stack-shift: 3px;
    --stack-shift-deep: 6px;
    position: absolute;
    border-radius: var(--card-radius);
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
  }
  .sg-cell.sz-medium {
    --card-radius: var(--sg-cell-radius, var(--radius-card));
    --stack-shift: 4px;
    --stack-shift-deep: 7px;
  }
  .sg-cell.tiny {
    --stack-shift: 1px;
    --stack-shift-deep: 2px;
  }
  .sg-cell.sz-expanded {
    --card-radius: min(calc(var(--sg-cell-radius, var(--radius-card)) * 9 / 8), calc(var(--sg-cell-radius, var(--radius-card)) + 1px));
    --stack-shift: 4.5px;
    --stack-shift-deep: 8px;
  }

  .sg-cell-body {
    container: cell-face / inline-size;
    position: relative;
    z-index: 2;
    width: 100%;
    height: 100%;
    border-radius: max(0px, calc(var(--card-radius) - 1px));
    overflow: hidden;
    background: inherit;
    transition:
      background-color 110ms ease,
      border-color 110ms ease,
      box-shadow 130ms ease;
  }

  /* Subtle archival stacked-card back-edges kept strictly within the cell footprint so they never cross territory contours */
  .sg-cell.is-stack {
    background: transparent;
    border: 0;
    box-shadow: none;
  }
  .sg-cell.is-stack .sg-cell-body {
    position: absolute;
    inset: 0 var(--stack-shift) var(--stack-shift) 0;
    width: auto;
    height: auto;
    border-radius: var(--card-radius);
    background: var(--cell-bg);
    border: 1px solid var(--cell-border);
  }
  .sg-cell.is-deep-stack .sg-cell-body {
    inset: 0 var(--stack-shift-deep) var(--stack-shift-deep) 0;
  }
  .sg-cell.is-stack::before {
    content: "";
    position: absolute;
    inset: var(--stack-shift) 0 0 var(--stack-shift);
    border-radius: var(--card-radius);
    background: color-mix(in srgb, var(--cell-bg) 78%, var(--bg-subtle));
    border: 1px solid color-mix(in srgb, var(--cell-contour) 58%, var(--cell-border));
    z-index: 1;
    pointer-events: none;
    transition: border-color 110ms ease, background-color 110ms ease;
  }
  .sg-cell.is-deep-stack::before {
    inset: var(--stack-shift) calc(var(--stack-shift-deep) - var(--stack-shift)) calc(var(--stack-shift-deep) - var(--stack-shift)) var(--stack-shift);
  }
  .sg-cell.is-deep-stack::after {
    content: "";
    position: absolute;
    inset: var(--stack-shift-deep) 0 0 var(--stack-shift-deep);
    border-radius: var(--card-radius);
    background: color-mix(in srgb, var(--cell-bg) 56%, var(--bg-canvas));
    border: 1px solid color-mix(in srgb, var(--cell-contour) 36%, var(--cell-border));
    z-index: 0;
    pointer-events: none;
    transition: border-color 110ms ease, background-color 110ms ease;
  }
  .sg-cell.is-stack:hover::before,
  .sg-cell.is-stack.selected::before {
    border-color: var(--cell-contour);
  }
  .sg-cell.is-deep-stack:hover::after,
  .sg-cell.is-deep-stack.selected::after {
    border-color: color-mix(in srgb, var(--cell-contour) 68%, var(--cell-border));
  }

  .sg-cell:hover:not(.selected):not(.is-stack) {
    background: var(--cell-hover);
    border-color: var(--cell-contour);
    z-index: 3;
  }
  .sg-cell.is-stack:hover:not(.selected) {
    z-index: 3;
  }
  .sg-cell.is-stack:hover:not(.selected) .sg-cell-body {
    background: var(--cell-hover);
    border-color: var(--cell-contour);
  }

  .sg-cell:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
    z-index: 7;
  }

  .sg-cell.affinity:not(.is-stack) {
    box-shadow: 0 0 0 1.5px var(--cell-contour);
    border-color: var(--cell-contour);
    z-index: 4;
  }
  .sg-cell.affinity.is-stack {
    z-index: 4;
  }
  .sg-cell.affinity.is-stack .sg-cell-body {
    box-shadow: 0 0 0 1.5px var(--cell-contour);
    border-color: var(--cell-contour);
  }

  .sg-cell.multi:not(.selected):not(.is-stack) {
    box-shadow: 0 0 0 2px var(--accent);
    z-index: 4;
  }
  .sg-cell.multi.is-stack:not(.selected) {
    z-index: 4;
  }
  .sg-cell.multi.is-stack:not(.selected) .sg-cell-body {
    box-shadow: 0 0 0 2px var(--accent);
  }

  .sg-cell.selected {
    color: var(--cell-sel-ink);
    z-index: 6;
  }
  .sg-cell.selected:not(.is-stack) {
    background: var(--cell-sel-bg);
    border-color: var(--accent);
    box-shadow: var(--shadow-toolbar);
  }
  .sg-cell.selected.is-stack .sg-cell-body {
    background: var(--cell-sel-bg);
    border-color: var(--accent);
    box-shadow: var(--shadow-toolbar);
  }
  /* Paint the selection ring on its own element so --shadow-toolbar: none never invalidates it. */
  .sg-selected-ring {
    position: absolute;
    inset: -1px;
    border-radius: var(--card-radius);
    box-shadow: 0 0 0 1.5px var(--accent);
    pointer-events: none;
    z-index: 4;
  }
  .sg-cell.is-stack > .sg-selected-ring {
    inset: 0 var(--stack-shift) var(--stack-shift) 0;
  }
  .sg-cell.is-deep-stack > .sg-selected-ring {
    inset: 0 var(--stack-shift-deep) var(--stack-shift-deep) 0;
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
    padding: 7px 8px;
    display: flex;
    flex-direction: column;
    gap: 5px;
    min-width: 0;
  }
  .sz-medium .sg-card-inner {
    padding: 10px 12px;
    gap: 6px;
  }
  .sz-expanded .sg-card-inner {
    padding: 14px 16px;
    gap: 8px;
  }

  .sg-head {
    display: flex;
    align-items: flex-start;
    gap: 5px;
    min-width: 0;
    flex: none;
  }
  .sz-expanded .sg-head {
    gap: 7px;
  }

  .sg-kind-badge {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    color: var(--cell-swatch);
    margin-top: 2px;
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
  .sz-medium .sg-ext-pill {
    font-size: 9.5px;
    padding: 2px 5px;
  }
  .sz-expanded .sg-ext-pill {
    font-size: 10px;
    padding: 3px 6px;
  }
  .selected .sg-ext-pill {
    background: color-mix(in srgb, var(--cell-sel-border) 20%, transparent);
    color: var(--cell-sel-ink);
  }

  .sg-title {
    font-size: 10.5px;
    font-weight: 600;
    line-height: 1.28;
    letter-spacing: -0.01em;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
    flex: 1 1 auto;
  }
  .sz-medium .sg-title {
    font-size: 12.5px;
    letter-spacing: -0.012em;
  }
  .sz-expanded .sg-title {
    font-size: 14px;
    letter-spacing: -0.016em;
    line-height: 1.32;
  }
  .code .sg-title {
    font-family: var(--font-mono);
    font-size: 10px;
  }
  .sz-medium.code .sg-title {
    font-size: 11.5px;
  }
  .sz-expanded.code .sg-title {
    font-size: 12.5px;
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
    line-height: 1.36;
  }

  .sg-badge-mono {
    font-size: 9px;
    line-height: 1;
    color: var(--cell-muted);
    font-variant-numeric: tabular-nums;
    margin-top: 2px;
    flex: none;
  }
  .sz-medium .sg-badge-mono {
    font-size: 10px;
  }
  .sz-expanded .sg-badge-mono {
    font-size: 11px;
  }
  .selected .sg-badge-mono {
    color: var(--cell-sel-muted);
  }

  /* Compact vector multi-item count + type badge */
  .sg-multi-badge {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    height: 15px;
    padding: 0 4.5px;
    border-radius: 4px;
    font-size: 8.5px;
    font-weight: 600;
    line-height: 1;
    font-variant-numeric: tabular-nums;
    flex: none;
    pointer-events: none;
  }
  .sz-medium .sg-multi-badge {
    height: 18px;
    padding: 0 6px;
    font-size: 10px;
    gap: 3.5px;
  }
  .sz-expanded .sg-multi-badge {
    height: 21px;
    padding: 0 7px;
    font-size: 10.5px;
    gap: 4px;
    border-radius: 5px;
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
    gap: 4px;
    margin-top: 3px;
    flex: 1;
    min-height: 0;
    overflow: hidden;
  }
  .sz-medium .sg-skeleton {
    gap: 6px;
  }
  .sg-skel-line {
    display: block;
    height: 3px;
    border-radius: 99px;
    background: var(--cell-skel);
    flex: none;
  }
  .sz-medium .sg-skel-line {
    height: 4px;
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
    -webkit-line-clamp: 3;
    line-clamp: 3;
    overflow-wrap: anywhere;
  }
  .sz-medium .sg-excerpt {
    font-size: 11px;
    line-height: 1.42;
    -webkit-line-clamp: 4;
    line-clamp: 4;
  }
  .sz-expanded .sg-excerpt {
    font-size: 12.5px;
    line-height: 1.5;
    -webkit-line-clamp: 7;
    line-clamp: 7;
  }
  .sg-excerpt.mono-code {
    font-family: var(--font-mono);
    font-size: 9px;
    line-height: 1.38;
  }
  .sz-medium .sg-excerpt.mono-code {
    font-size: 10.5px;
  }
  .sz-expanded .sg-excerpt.mono-code {
    font-size: 11.5px;
    line-height: 1.48;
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
    padding-top: 4px;
    border-top: 1px solid color-mix(in srgb, var(--cell-border) 70%, transparent);
    font-size: 9.5px;
    color: var(--cell-muted);
  }
  .sz-expanded .sg-foot {
    gap: 7px;
    padding-top: 7px;
    font-size: 11px;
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
  .sg-cell.visual.sz-expanded .sg-cell-body {
    padding: 4px;
  }
  .sg-media-frame {
    position: relative;
    width: 100%;
    height: 100%;
    border-radius: max(0px, calc(var(--card-radius) - 3px));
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
    z-index: 2;
  }
  .sg-media-base,
  .sg-media-hires {
    width: 100%;
    height: 100%;
    display: block;
  }
  .sg-media-frame img:not(.svg-mat) { object-fit: cover; }
  .sg-media-hires {
    position: absolute;
    inset: 0;
    opacity: 0;
    transition: opacity 110ms ease;
  }
  .sg-media-hires.ready {
    opacity: 1;
  }
  .sg-media-pill {
    position: absolute;
    top: 5px;
    left: 5px;
    z-index: 3;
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
  .sz-expanded .sg-media-pill {
    top: 8px;
    left: 8px;
    padding: 3px 7px;
    font-size: 11px;
    gap: 4px;
  }
  .sg-visual-top-right {
    position: absolute;
    top: 5px;
    right: 5px;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    z-index: 3;
  }
  .sz-expanded .sg-visual-top-right {
    top: 8px;
    right: 8px;
    gap: 5px;
  }
  .sg-cell.visual.tiny .sg-cell-body { padding: 1px; }
  .tiny .sg-visual-top-right, .tiny .sg-media-pill {
    inset: 50% auto auto 50%;
    transform: translate(-50%, -50%);
  }
  .tiny .sg-media-pill, .tiny .sg-multi-badge { padding-inline: 2px; }
  .tiny .sg-card-inner { padding: 3px; }
  .tiny .sg-head:has(.sg-multi-badge, .sg-badge-mono) {
    justify-content: center;
  }
  .tiny .sg-head:has(.sg-multi-badge, .sg-badge-mono) > :is(.sg-kind-badge, .sg-title, .sg-ext-pill) {
    display: none;
  }
  @container cell-face (width < 110px) {
    .sg-card-inner:has(.file-stack) { padding-inline: 4px; }
    .file-stack {
      gap: 3px;
      align-items: center;
      justify-content: space-between;
    }
    .file-stack .sg-title { display: none; }
    .file-stack .sg-ext-pill { flex-shrink: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; }
    .file-stack .sg-multi-badge { padding-inline: 2px; }
  }
  .sg-media-caption {
    position: absolute;
    inset: auto 0 0 0;
    z-index: 3;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 12px 7px 5px;
    background: linear-gradient(
      to top,
      color-mix(in srgb, var(--bg-media) 84%, transparent),
      transparent
    );
    color: var(--media-light);
    pointer-events: none;
  }
  .sz-medium .sg-media-caption {
    padding: 16px 9px 7px;
  }
  .sz-expanded .sg-media-caption {
    padding: 22px 12px 9px;
  }
  .sg-media-title {
    font-size: 9.5px;
    font-weight: 500;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
  }
  .sz-medium .sg-media-title {
    font-size: 11.5px;
  }
  .sz-expanded .sg-media-title {
    font-size: 12.5px;
  }
  .sg-media-meta {
    font-size: 8.5px;
    opacity: 0.86;
    flex: none;
  }
  .sz-medium .sg-media-meta {
    font-size: 10px;
  }
  .sz-expanded .sg-media-meta {
    font-size: 11px;
  }

  /* Audio cell waveform */
  .sg-wave {
    width: 100%;
    height: 28px;
    margin-top: auto;
    margin-bottom: auto;
    color: var(--cell-swatch);
    opacity: 0.88;
  }
  .sz-medium .sg-wave {
    height: 44px;
  }
  .sz-expanded .sg-wave {
    height: 66px;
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
    font-size: 9.5px;
    color: var(--cell-muted);
    min-width: 0;
  }
  .sz-expanded .sg-audio-meta {
    font-size: 11px;
    gap: 8px;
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
    font-size: 9px;
    color: var(--cell-muted);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
    flex: 1 1 auto;
  }
  .sz-medium .sg-domain {
    font-size: 10.5px;
  }
  .sz-expanded .sg-domain {
    font-size: 11.5px;
  }
  .selected .sg-domain {
    color: var(--cell-sel-muted);
  }
  .sg-link-body {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    min-height: 0;
    flex: 1;
    overflow: hidden;
  }
  .sz-expanded .sg-link-body {
    gap: 11px;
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
  .sz-medium .sg-link-thumb-frame {
    width: 44px;
    height: 44px;
  }
  .sz-expanded .sg-link-thumb-frame {
    width: 58px;
    height: 58px;
    border-radius: 6px;
  }
  .sg-link-thumb-frame.is-favicon {
    width: 24px;
    height: 24px;
    padding: 4px;
    background: var(--favicon-mat);
  }
  .sz-expanded .sg-link-thumb-frame.is-favicon {
    width: 30px;
    height: 30px;
    padding: 5px;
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
    gap: 4px;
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
  .sz-expanded .sg-card-corner {
    bottom: 8px;
    right: 8px;
  }
  .lod-3 .sg-card-corner {
    bottom: 26px;
    right: 7px;
  }
  .lod-3.sz-expanded .sg-card-corner {
    bottom: 34px;
    right: 10px;
  }

  .sg-shelf-dot {
    display: grid;
    flex: none;
    place-items: center;
    width: 16px;
    height: 16px;
    border-radius: 4px;
    background: var(--action-primary-bg);
    color: var(--action-primary-ink);
    pointer-events: none;
  }
  .sz-expanded .sg-shelf-dot {
    width: 20px;
    height: 20px;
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
  .sz-expanded .sg-cell-actions {
    padding: 2px;
    gap: 3px;
    border-radius: 6px;
  }
  .sg-actions-visual {
    background: color-mix(in srgb, var(--bg-media) 80%, transparent);
    border-color: color-mix(in srgb, var(--media-light) 18%, transparent);
  }
  .sg-cell.selected .sg-cell-actions,
  .sg-cell-actions:focus-within {
    opacity: 1;
    pointer-events: auto;
  }
  @media (hover: hover) {
    .sg-cell:hover .sg-cell-actions {
      opacity: 1;
      pointer-events: auto;
    }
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
  .sz-medium .sg-quick-btn {
    width: 20px;
    height: 20px;
    border-radius: 4px;
  }
  .sz-expanded .sg-quick-btn {
    width: 24px;
    height: 24px;
    border-radius: 4.5px;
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
