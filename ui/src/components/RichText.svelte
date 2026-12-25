<script module lang="ts">
  let nextFootnoteScope = 0;
</script>

<script lang="ts">
  import { SvelteSet } from 'svelte/reactivity';
  import { resolveAssetUrl } from '../lib/api';
  import {
    capsuleIdFromUrl,
    cleanExternalFigureUrl,
    formatOmissionReason,
    isInlineFigureUrl,
    isMeaningfulFigureCaption,
    linkMediaMap,
    mediaNeedsMat,
    omissionKindTitle,
    shouldShowAltAsCaption
  } from '../lib/article';
  import { loadArticleVisualBundle, type LoadedVisualBundle } from '../lib/articleCapsule';
  import { copyTextWithFallback } from '../lib/assetActions';
  import { channelLabel } from '../lib/channels';
  import { safeExternalLink } from '../lib/externalLink';
  import { parseMarkdown, type Block, type CalloutTone, type Inline } from '../lib/markdown';
  import { parseTeXToMathML } from '../lib/math';
  import type { ArticleOmission, ArticleOmissionKind, ArticleVisualCapsule, LinkMedia } from '../lib/types';
  import ArticleCapsule from './ArticleCapsule.svelte';
  import CodeBlock from './CodeBlock.svelte';
  import FigureZoomModal, { type CapsuleZoomTarget } from './FigureZoomModal.svelte';
  import Icon, { type IconName } from './Icon.svelte';
  import MathNode from './MathNode.svelte';
  import MermaidBlock from './MermaidBlock.svelte';
  import TagLabel from './TagLabel.svelte';

  let {
    body,
    itemId,
    compact = false,
    article,
    media,
    mediaHydrated = false,
    visualBundleUrl = '',
    visualStyleUrl = '',
    articleUrl = '',
    omissions,
    preferSourceBlocks = false,
    onFailedMediaChange,
    onFailedCapsulesChange,
    onRefreshArticle,
    onClickTag,
    onJumpChannel
  }: {
    body: string | Block[];
    itemId?: string;
    compact?: boolean;
    article?: 'inline' | 'reader' | 'preview';
    media?: LinkMedia[];
    mediaHydrated?: boolean;
    visualBundleUrl?: string;
    visualStyleUrl?: string;
    articleUrl?: string;
    omissions?: ArticleOmission[];
    preferSourceBlocks?: boolean;
    onFailedMediaChange?: (failed: ReadonlySet<string>) => void;
    onFailedCapsulesChange?: (failed: ReadonlySet<string>) => void;
    onRefreshArticle?: () => void;
    onClickTag?: (name: string) => void;
    onJumpChannel?: (slug: string) => void;
  } = $props();

  const blocks = $derived(typeof body === 'string' ? parseMarkdown(compact ? body.slice(0, 800) : body) : body);
  const revealed = new SvelteSet<Inline>();
  const failedMedia = new SvelteSet<string>();
  const failedCapsules = new SvelteSet<string>();
  const canRenderFigures = $derived(!compact && (article === 'reader' || article === 'inline'));
  const mediaByUrl = $derived(canRenderFigures && media?.length ? linkMediaMap(media) : null);
  const omissionsById = $derived.by(() => {
    const map = new Map<string, ArticleOmission>();
    for (const entry of omissions ?? []) {
      if (entry.id) map.set(entry.id, entry);
    }
    return map;
  });
  const safeArticleHref = $derived(articleUrl && safeExternalLink(articleUrl) ? articleUrl : '');
  const fnScope = `wzyrm-fn-${++nextFootnoteScope}`;

  let rootEl = $state<HTMLElement>();
  let zoomed = $state<{ media?: LinkMedia; capsuleView?: CapsuleZoomTarget; alt: string; sourceUrl: string } | null>(null);
  let loadedVisual = $state<LoadedVisualBundle | null>(null);
  let visualBundleLoading = $state(false);
  let copiedMath = $state<string | null>(null);
  let copyTimer: ReturnType<typeof setTimeout>;

  $effect(() => {
    void media;
    failedMedia.clear();
    onFailedMediaChange?.(failedMedia);
  });

  $effect(() => {
    const bundleUrl = canRenderFigures ? visualBundleUrl.trim() : '';
    const styleUrl = canRenderFigures ? visualStyleUrl.trim() : '';
    failedCapsules.clear();
    onFailedCapsulesChange?.(failedCapsules);
    if (!bundleUrl) {
      loadedVisual = null;
      visualBundleLoading = false;
      return;
    }
    let cancelled = false;
    visualBundleLoading = true;
    loadArticleVisualBundle(bundleUrl, styleUrl)
      .then((res) => {
        if (cancelled) return;
        loadedVisual = res;
        visualBundleLoading = false;
        if (!res) {
          failedCapsules.add('__bundle__');
          onFailedCapsulesChange?.(new Set(failedCapsules));
        }
      })
      .catch(() => {
        if (cancelled) return;
        loadedVisual = null;
        visualBundleLoading = false;
        failedCapsules.add('__bundle__');
        onFailedCapsulesChange?.(new Set(failedCapsules));
      });
    return () => {
      cancelled = true;
    };
  });

  $effect(() => () => clearTimeout(copyTimer));

  type ImageInline = Extract<Inline, { kind: 'image' }>;

  function recordFailedMedia(blobUrl: string) {
    if (failedMedia.has(blobUrl)) return;
    failedMedia.add(blobUrl);
    onFailedMediaChange?.(new Set(failedMedia));
  }

  function recordFailedCapsule(capId: string) {
    if (failedCapsules.has(capId)) return;
    failedCapsules.add(capId);
    onFailedCapsulesChange?.(new Set(failedCapsules));
  }

  function resolveCapsuleForImage(node: ImageInline): { id: string; capsule: ArticleVisualCapsule } | undefined {
    if (!canRenderFigures || !loadedVisual) return undefined;
    const target = node.src ?? node.href;
    const capId = capsuleIdFromUrl(target) ?? capsuleIdFromUrl(node.href);
    if (!capId || failedCapsules.has(capId) || failedCapsules.has('__bundle__')) return undefined;
    const hit = loadedVisual.bundle.capsules?.[capId] ?? loadedVisual.bundle.capsules?.[target];
    return hit ? { id: capId, capsule: hit } : undefined;
  }

  function isPendingCapsuleImage(node: ImageInline): boolean {
    if (!canRenderFigures || !visualBundleUrl.trim() || !visualBundleLoading) return false;
    const target = node.src ?? node.href;
    return Boolean(capsuleIdFromUrl(target) ?? capsuleIdFromUrl(node.href));
  }

  function standaloneCapsule(block: Block): { node: ImageInline; id: string; capsule: ArticleVisualCapsule } | undefined {
    const found = standaloneImageNode(block);
    if (!found) return undefined;
    const hit = resolveCapsuleForImage(found);
    return hit ? { node: found, id: hit.id, capsule: hit.capsule } : undefined;
  }

  function standalonePendingCapsule(block: Block): ImageInline | undefined {
    const found = standaloneImageNode(block);
    if (!found || !isPendingCapsuleImage(found)) return undefined;
    return found;
  }

  function cachedFigure(node: ImageInline): LinkMedia | undefined {
    if (!mediaByUrl) return undefined;
    const key = node.src ?? node.href;
    const hit = mediaByUrl.get(key) ?? mediaByUrl.get(node.href);
    if (!hit || failedMedia.has(hit.blob_url)) return undefined;
    return hit;
  }

  function standaloneImageNode(block: Block): ImageInline | undefined {
    if (block.kind !== 'paragraph') return undefined;
    let found: ImageInline | undefined;
    for (const child of block.children) {
      if (child.kind === 'image') {
        if (found) return undefined;
        found = child;
      } else if (child.kind === 'text' && !child.value.trim()) {
        continue;
      } else {
        return undefined;
      }
    }
    return found;
  }

  function standaloneFigure(block: Block): { node: ImageInline; media: LinkMedia } | undefined {
    if (!mediaByUrl) return undefined;
    const found = standaloneImageNode(block);
    if (!found) return undefined;
    const hit = cachedFigure(found);
    return hit ? { node: found, media: hit } : undefined;
  }

  function standaloneMissingFigure(block: Block): { node: ImageInline; isInline: boolean; href: string } | undefined {
    if (!canRenderFigures) return undefined;
    const found = standaloneImageNode(block);
    if (!found) return undefined;
    if (resolveCapsuleForImage(found) || isPendingCapsuleImage(found)) return undefined;
    if (cachedFigure(found)) return undefined;
    const target = found.src ?? found.href;
    const inline = isInlineFigureUrl(target);
    const hit = mediaByUrl?.get(target) ?? mediaByUrl?.get(found.href);
    const failed = Boolean(hit && failedMedia.has(hit.blob_url));
    if (!inline && !mediaHydrated && !failed) return undefined;
    const cleaned = cleanExternalFigureUrl(found.href, safeArticleHref);
    const href = cleaned && safeExternalLink(cleaned) ? cleaned : safeArticleHref;
    return { node: found, isInline: inline, href };
  }

  function figureImgStyle(entry: LinkMedia): string | undefined {
    if (entry.width && entry.height && entry.width > 0 && entry.height > 0) {
      return `width: min(100%, ${entry.width}px); aspect-ratio: ${entry.width} / ${entry.height};`;
    }
    return undefined;
  }

  function isItalicCaptionBlock(block?: Block): boolean {
    if (!block || block.kind !== 'paragraph' || block.children.length !== 1) return false;
    return block.children[0].kind === 'em';
  }

  function calloutLabel(tone: CalloutTone): string {
    switch (tone) {
      case 'tip': return 'Tip';
      case 'important': return 'Important';
      case 'warning': return 'Warning';
      case 'caution': return 'Caution';
      default: return 'Note';
    }
  }

  function calloutIcon(tone: CalloutTone): IconName {
    return tone === 'warning' || tone === 'caution' || tone === 'important' ? 'alert-circle' : 'info';
  }

  function omissionIcon(kind: ArticleOmissionKind): IconName {
    switch (kind) {
      case 'video': return 'video';
      case 'audio': return 'waveform';
      case 'image_failed':
      case 'svg_failed': return 'image';
      case 'truncated': return 'file-text';
      default: return 'app-window';
    }
  }

  function scrollToElement(id: string) {
    const target = rootEl?.querySelector<HTMLElement>(`#${CSS.escape(id)}`);
    target?.scrollIntoView({ block: 'center', behavior: 'smooth' });
  }

  function isMathFence(block: Extract<Block, { kind: 'fence' }>): boolean {
    return !compact && Boolean(article && article !== 'preview') && /^(?:math|latex|tex)$/i.test(block.language);
  }

  function isMermaidFence(block: Extract<Block, { kind: 'fence' }>): boolean {
    return !compact && Boolean(article && article !== 'preview') && block.language.toLowerCase() === 'mermaid';
  }

  async function copyMath(event: MouseEvent, tex: string) {
    event.stopPropagation();
    const ok = await copyTextWithFallback(tex, itemId);
    copiedMath = ok ? tex : null;
    clearTimeout(copyTimer);
    copyTimer = setTimeout(() => { copiedMath = null; }, 1200);
  }
</script>

{#snippet mathBlockView(tex: string)}
  {@const parsed = !preferSourceBlocks ? parseTeXToMathML(tex) : null}
  <div class="article-math-block" data-article-math>
    {#if parsed}
      <div class="article-math-scroll">
        <math display="block">
          {#each parsed as node}
            <MathNode {node} />
          {/each}
        </math>
      </div>
      {#if !compact}
        <button
          type="button"
          class="math-copy-btn"
          data-search-ignore
          aria-label="Copy TeX equation"
          onclick={(e) => copyMath(e, tex)}
        >
          <Icon name={copiedMath === tex ? 'check' : 'copy'} size={12} />
          <span>{copiedMath === tex ? 'Copied' : 'TeX'}</span>
        </button>
      {/if}
    {:else}
      <CodeBlock code={tex} language="tex" {itemId} compact={compact || article === 'preview'} />
    {/if}
  </div>
{/snippet}

{#snippet omissionStrip(kind: ArticleOmissionKind, label: string, reason: string, href: string, showRefresh = false)}
  <aside class="article-omission" data-article-omission={kind} data-search-ignore>
    <div class="omission-main">
      <Icon name={omissionIcon(kind)} size={14} class="omission-icon" />
      <div class="omission-copy">
        <span class="omission-title">{label || omissionKindTitle(kind)}</span>
        <span class="omission-reason">{formatOmissionReason(kind, reason)}</span>
      </div>
    </div>
    <div class="omission-actions">
      {#if showRefresh && onRefreshArticle}
        <button type="button" class="omission-action-btn" onclick={onRefreshArticle}>
          <Icon name="refresh" size={12} />
          <span>Re-archive</span>
        </button>
      {/if}
      {#if href}
        <a class="omission-link" {href} target="_blank" rel="noopener noreferrer">
          <span>Open original</span>
          <Icon name="external-link" size={12} />
        </a>
      {/if}
    </div>
  </aside>
{/snippet}

{#snippet inlineOmissionPill(kind: ArticleOmissionKind, label: string, reason: string, href: string, showRefresh = false)}
  <span class="article-omission-inline" data-article-omission={kind} data-search-ignore>
    <Icon name={omissionIcon(kind)} size={12} class="omission-inline-icon" />
    <span class="omission-inline-label">{label || omissionKindTitle(kind)}</span>
    <span class="omission-inline-reason">{formatOmissionReason(kind, reason)}</span>
    {#if showRefresh && onRefreshArticle}
      <button type="button" class="omission-inline-action" onclick={onRefreshArticle}>
        <Icon name="refresh" size={11} />
        <span>Re-archive</span>
      </button>
    {/if}
    {#if href}
      <a class="omission-inline-link" {href} target="_blank" rel="noopener noreferrer">
        <span>Open original</span>
        <Icon name="external-link" size={11} />
      </a>
    {/if}
  </span>
{/snippet}

{#snippet inline(nodes: Inline[], interactive: boolean)}
  {#each nodes as node}
    {#if node.kind === 'text'}
      {node.value}
    {:else if node.kind === 'break'}
      <br />
    {:else if node.kind === 'code'}
      <code>{node.value}</code>
    {:else if node.kind === 'math'}
      {@const parsed = !preferSourceBlocks && !compact ? parseTeXToMathML(node.value) : null}
      {#if parsed}
        <span class="article-math-inline" data-article-math-inline>
          <math display="inline">
            {#each parsed as m}
              <MathNode node={m} />
            {/each}
          </math>
        </span>
      {:else}
        <code class="math-inline-source">{node.value}</code>
      {/if}
    {:else if node.kind === 'footnoteRef'}
      {#if interactive}
        <sup class="footnote-ref" id={`${fnScope}-ref-${node.id}`}>
          <button
            type="button"
            aria-label={`Footnote ${node.label}`}
            onclick={() => scrollToElement(`${fnScope}-def-${node.id}`)}
          >
            {node.label}
          </button>
        </sup>
      {:else}
        <sup class="footnote-ref">{node.label}</sup>
      {/if}
    {:else if node.kind === 'tag'}
      {#if interactive && onClickTag}
        <button type="button" class="mention" onclick={() => onClickTag?.(node.value)}><TagLabel name={node.value} /></button>
      {:else}
        <span class="mention"><TagLabel name={node.value} /></span>
      {/if}
    {:else if node.kind === 'channel'}
      {#if interactive && onJumpChannel}
        <button type="button" class="mention channel" title={channelLabel(node.value)}
          onclick={() => onJumpChannel?.(node.value)}>#{node.value}</button>
      {:else}
        #{node.value}
      {/if}
    {:else if node.kind === 'omission'}
      {@const matched = node.id ? omissionsById.get(node.id) : undefined}
      {@const kind = matched?.kind ?? node.omissionKind}
      {@const rawTarget = (node.sourceUrl && safeExternalLink(node.sourceUrl) ? node.sourceUrl : '') || (matched?.source_url && safeExternalLink(matched.source_url) ? matched.source_url : '') || safeArticleHref}
      {@const cleanHref = cleanExternalFigureUrl(rawTarget, safeArticleHref)}
      {@const targetHref = cleanHref && safeExternalLink(cleanHref) ? cleanHref : safeArticleHref}
      {@render inlineOmissionPill(
        kind,
        node.label || matched?.label || '',
        formatOmissionReason(kind, matched?.reason),
        targetHref,
        matched?.reason === 'archived_asset_missing' || (kind === 'svg_failed' && isInlineFigureUrl(rawTarget))
      )}
    {:else if node.kind === 'image'}
      {@const capHit = resolveCapsuleForImage(node)}
      {@const cached = !capHit ? cachedFigure(node) : undefined}
      {#if capHit && loadedVisual}
        <span class="inline-capsule-wrap" data-article-capsule-inline>
          <ArticleCapsule
            bundle={loadedVisual.bundle}
            css={loadedVisual.css}
            capsule={capHit.capsule}
            {media}
            alt={node.value || capHit.capsule.alt || ''}
            onZoom={() => {
              zoomed = {
                capsuleView: {
                  bundle: loadedVisual!.bundle,
                  css: loadedVisual!.css,
                  capsule: capHit.capsule,
                  media
                },
                alt: node.value || capHit.capsule.alt || '',
                sourceUrl: cleanExternalFigureUrl(node.href, safeArticleHref)
              };
            }}
            onError={() => recordFailedCapsule(capHit.id)}
          />
        </span>
      {:else if isPendingCapsuleImage(node)}
        <span class="article-capsule-loading-inline" data-article-capsule-loading data-search-ignore aria-hidden="true"></span>
      {:else if cached}
        {@const needsMat = mediaNeedsMat(cached)}
        <button
          type="button"
          class="inline-figure-frame"
          class:has-mat={needsMat}
          data-article-figure-inline
          aria-label={isMeaningfulFigureCaption(node.value) ? `Inspect ${node.value}` : 'Inspect image'}
          onclick={() => { zoomed = { media: cached, alt: node.value, sourceUrl: cleanExternalFigureUrl(node.href, safeArticleHref) }; }}
        >
          <img
            src={resolveAssetUrl(cached.blob_url)}
            alt={node.value || ''}
            width={cached.width || undefined}
            height={cached.height || undefined}
            style={figureImgStyle(cached)}
            loading="lazy"
            decoding="async"
            draggable="false"
            onerror={() => recordFailedMedia(cached.blob_url)}
          />
        </button>
      {:else}
        {@const target = node.src ?? node.href}
        {@const isInlineFig = isInlineFigureUrl(target)}
        {@const rawHit = mediaByUrl?.get(target) ?? mediaByUrl?.get(node.href)}
        {@const runtimeFailed = Boolean(rawHit && failedMedia.has(rawHit.blob_url))}
        {@const cleanInlineHref = cleanExternalFigureUrl(node.href, safeArticleHref)}
        {@const safeHref = cleanInlineHref && safeExternalLink(cleanInlineHref) ? cleanInlineHref : safeArticleHref}
        {#if canRenderFigures && (isInlineFig || mediaHydrated || runtimeFailed)}
          {@const missKind = isInlineFig || rawHit?.mime_type === 'image/svg+xml' ? 'svg_failed' : 'image_failed'}
          {@render inlineOmissionPill(
            missKind,
            isMeaningfulFigureCaption(node.value) ? node.value.trim() : '',
            formatOmissionReason(missKind, isInlineFig ? 'archived_asset_missing' : 'remote_image_unavailable'),
            safeHref,
            isInlineFig
          )}
        {:else if safeHref}
          <a class="figure" data-search-ignore href={safeHref} target="_blank" rel="noopener noreferrer">
            <Icon name="image" size={14} />{node.value || 'View image'}
          </a>
        {:else}
          <span class="figure" data-search-ignore><Icon name="image" size={14} />{node.value || 'Image unavailable'}</span>
        {/if}
      {/if}
    {:else if node.kind === 'link' || node.kind === 'url'}
      {@const href = node.kind === 'link' ? node.href : node.value}
      {#if interactive}
        <a {href} title={node.kind === 'link' ? href : undefined} target="_blank" rel="noopener noreferrer" draggable="false">{#if node.kind === 'link'}{@render inline(node.children, false)}{:else}{node.value}{/if}</a>
      {:else if node.kind === 'link'}
        <span class="link">{@render inline(node.children, false)}</span>
      {:else}
        <span class="link">{node.value}</span>
      {/if}
    {:else if node.kind === 'spoiler'}
      {#if !interactive}
        <span class="spoiler"><span aria-hidden="true">{@render inline(node.children, false)}</span></span>
      {:else if revealed.has(node)}
        <span class="revealed">{@render inline(node.children, true)}</span>
      {:else}
        <button type="button" class="spoiler" aria-label="Reveal spoiler" onclick={() => revealed.add(node)}>
          <span aria-hidden="true">{@render inline(node.children, false)}</span>
        </button>
      {/if}
    {:else if node.kind === 'strong'}
      <strong>{@render inline(node.children, interactive)}</strong>
    {:else if node.kind === 'em'}
      <em>{@render inline(node.children, interactive)}</em>
    {:else if node.kind === 'strike'}
      <s>{@render inline(node.children, interactive)}</s>
    {:else if node.kind === 'underline'}
      <u>{@render inline(node.children, interactive)}</u>
    {/if}
  {/each}
{/snippet}

{#snippet content(parts: Block[])}
  {#each parts as block, idx}
    {@const cap = standaloneCapsule(block)}
    {@const pendingCap = !cap ? standalonePendingCapsule(block) : undefined}
    {@const fig = !cap && !pendingCap ? standaloneFigure(block) : undefined}
    {@const missingFig = !cap && !pendingCap && !fig ? standaloneMissingFigure(block) : undefined}
    {#if cap && loadedVisual}
      {@const hasInternalCaption = Boolean(cap.capsule.html && /<figcaption\b/i.test(cap.capsule.html))}
      {@const showCaption = !hasInternalCaption && shouldShowAltAsCaption(cap.node.value, isItalicCaptionBlock(parts[idx + 1]))}
      <figure class="article-figure article-figure-capsule" data-article-figure>
        <ArticleCapsule
          bundle={loadedVisual.bundle}
          css={loadedVisual.css}
          capsule={cap.capsule}
          {media}
          alt={cap.node.value || cap.capsule.alt || ''}
          onZoom={() => {
            zoomed = {
              capsuleView: {
                bundle: loadedVisual!.bundle,
                css: loadedVisual!.css,
                capsule: cap.capsule,
                media
              },
              alt: cap.node.value || cap.capsule.alt || '',
              sourceUrl: cleanExternalFigureUrl(cap.node.href, safeArticleHref)
            };
          }}
          onError={() => recordFailedCapsule(cap.id)}
        />
        {#if showCaption}
          <figcaption class="article-figcaption">{cap.node.value.trim()}</figcaption>
        {/if}
      </figure>
    {:else if pendingCap}
      <figure class="article-figure article-figure-capsule" data-article-capsule-loading data-search-ignore>
        <div class="article-capsule-skeleton" aria-hidden="true"></div>
      </figure>
    {:else if fig}
      {@const needsMat = mediaNeedsMat(fig.media)}
      {@const hasDims = Boolean(fig.media.width && fig.media.height)}
      {@const showCaption = shouldShowAltAsCaption(fig.node.value, isItalicCaptionBlock(parts[idx + 1]))}
      <figure class="article-figure" data-article-figure>
        <button
          type="button"
          class="article-figure-frame"
          class:has-mat={needsMat}
          class:is-svg-unknown-size={fig.media.mime_type === 'image/svg+xml' && !hasDims}
          aria-label={isMeaningfulFigureCaption(fig.node.value) ? `Inspect ${fig.node.value}` : 'Inspect figure'}
          onclick={() => { zoomed = { media: fig.media, alt: fig.node.value, sourceUrl: cleanExternalFigureUrl(fig.node.href, safeArticleHref) }; }}
        >
          <img
            src={resolveAssetUrl(fig.media.blob_url)}
            alt={fig.node.value || ''}
            width={fig.media.width || undefined}
            height={fig.media.height || undefined}
            style={figureImgStyle(fig.media)}
            loading="lazy"
            decoding="async"
            draggable="false"
            onerror={() => recordFailedMedia(fig.media.blob_url)}
          />
        </button>
        {#if showCaption}
          <figcaption class="article-figcaption">{fig.node.value.trim()}</figcaption>
        {/if}
      </figure>
    {:else if missingFig}
      {@render omissionStrip(
        missingFig.isInline ? 'svg_failed' : 'image_failed',
        isMeaningfulFigureCaption(missingFig.node.value) ? missingFig.node.value.trim() : '',
        formatOmissionReason(
          missingFig.isInline ? 'svg_failed' : 'image_failed',
          missingFig.isInline ? 'archived_asset_missing' : 'remote_image_unavailable'
        ),
        missingFig.href,
        missingFig.isInline
      )}
    {:else if block.kind === 'omission'}
      {@const matched = block.id ? omissionsById.get(block.id) : undefined}
      {@const kind = matched?.kind ?? block.omissionKind}
      {@const rawTarget = (block.sourceUrl && safeExternalLink(block.sourceUrl) ? block.sourceUrl : '') || (matched?.source_url && safeExternalLink(matched.source_url) ? matched.source_url : '') || safeArticleHref}
      {@const cleanHref = cleanExternalFigureUrl(rawTarget, safeArticleHref)}
      {@const targetHref = cleanHref && safeExternalLink(cleanHref) ? cleanHref : safeArticleHref}
      {@render omissionStrip(
        kind,
        block.label || matched?.label || '',
        formatOmissionReason(kind, matched?.reason),
        targetHref,
        matched?.reason === 'archived_asset_missing' || (kind === 'svg_failed' && isInlineFigureUrl(rawTarget))
      )}
    {:else if block.kind === 'table'}
      <div class="article-table-wrap" data-article-table-scroll>
        <table class="article-table">
          <thead>
            <tr>
              {#each block.header as cell, cIdx}
                <th style:text-align={block.align[cIdx] ?? undefined}>{@render inline(cell, !compact)}</th>
              {/each}
            </tr>
          </thead>
          {#if block.rows.length}
            <tbody>
              {#each block.rows as row}
                <tr>
                  {#each row as cell, cIdx}
                    <td style:text-align={block.align[cIdx] ?? undefined}>{@render inline(cell, !compact)}</td>
                  {/each}
                </tr>
              {/each}
            </tbody>
          {/if}
        </table>
      </div>
    {:else if block.kind === 'callout'}
      <aside class="article-callout" data-callout-tone={block.tone}>
        <div class="callout-header">
          <span class="callout-icon" data-search-ignore><Icon name={calloutIcon(block.tone)} size={14} /></span>
          {#if block.title}
            <span class="callout-title">{block.title}</span>
          {:else}
            <span class="callout-title" data-search-ignore>{calloutLabel(block.tone)}</span>
          {/if}
        </div>
        {#if block.blocks.length}
          <div class="callout-body">{@render content(block.blocks)}</div>
        {/if}
      </aside>
    {:else if block.kind === 'details'}
      <details class="article-details">
        <summary>
          <span class="details-chevron" data-search-ignore><Icon name="chevron-right" size={13} /></span>
          <span class="details-summary-text">{@render inline(block.summary, !compact)}</span>
        </summary>
        {#if block.blocks.length}
          <div class="details-body">{@render content(block.blocks)}</div>
        {/if}
      </details>
    {:else if block.kind === 'deflist'}
      <dl class="article-dl">
        {#each block.items as item}
          <dt>{@render inline(item.term, !compact)}</dt>
          {#each item.definitions as defBlocks}
            <dd>{@render content(defBlocks)}</dd>
          {/each}
        {/each}
      </dl>
    {:else if block.kind === 'footnotes'}
      <section class="article-footnotes" aria-label="Footnotes">
        <ol>
          {#each block.items as fn}
            <li id={`${fnScope}-def-${fn.id}`}>
              <div class="footnote-body">{@render content(fn.blocks)}</div>
              {#if !compact}
                <button
                  type="button"
                  class="footnote-back"
                  data-search-ignore
                  aria-label={`Back to footnote ${fn.label}`}
                  onclick={() => scrollToElement(`${fnScope}-ref-${fn.id}`)}
                >
                  <Icon name="arrow-up" size={11} />
                </button>
              {/if}
            </li>
          {/each}
        </ol>
      </section>
    {:else if block.kind === 'math'}
      {@render mathBlockView(block.value)}
    {:else if block.kind === 'fence'}
      {#if isMathFence(block)}
        {@render mathBlockView(block.value)}
      {:else if isMermaidFence(block)}
        <MermaidBlock code={block.value} {itemId} {compact} preferSource={preferSourceBlocks} />
      {:else}
        {#key block.value}
          <CodeBlock code={block.value} language={block.language} {itemId} compact={compact || article === 'preview'} />
        {/key}
      {/if}
    {:else if block.kind === 'heading'}
      <svelte:element this={'h' + block.level} class="heading">{@render inline(block.children, !compact)}</svelte:element>
    {:else if block.kind === 'quote'}
      <blockquote>{@render content(block.blocks)}</blockquote>
    {:else if block.kind === 'list'}
      <svelte:element this={block.start == null ? 'ul' : 'ol'} start={block.start}>
        {#each block.items as row}
          <li class:task={row.checked != null}>
            {#if row.checked != null}
              <span class="box" class:checked={row.checked} role="img" aria-label={row.checked ? 'Completed' : 'To do'}>
                {#if row.checked}<Icon name="check" size={11} strokeWidth={2} />{/if}
              </span>
            {/if}
            {@render inline(row.children, !compact)}
            {#if row.blocks}{@render content(row.blocks)}{/if}
          </li>
        {/each}
      </svelte:element>
    {:else if block.kind === 'rule'}
      <hr />
    {:else}
      <p class:subtext={block.kind === 'subtext'}>{@render inline(block.children, !compact)}</p>
    {/if}
  {/each}
{/snippet}

<div bind:this={rootEl} data-message-body={!article || undefined} data-article-body={article} class="message-body" class:compact>{@render content(blocks)}</div>

{#if zoomed}
  <FigureZoomModal
    media={zoomed.media}
    capsuleView={zoomed.capsuleView}
    alt={zoomed.alt}
    sourceUrl={zoomed.sourceUrl}
    onClose={() => { zoomed = null; }}
  />
{/if}

<style>
  .message-body {
    min-width: 0;
    max-width: 100%;
    color: var(--ink-primary);
    font-size: 13.5px;
    line-height: 1.55;
    overflow-wrap: anywhere;
    user-select: text;
  }
  .message-body > :global(* + *), blockquote > :global(* + *), .callout-body > :global(* + *), .details-body > :global(* + *) { margin-top: 6px; }
  p, li, .heading { white-space: pre-wrap; }
  strong { font-weight: 600; }
  u { text-underline-offset: 2px; }
  a, .link, .channel { color: var(--accent); }
  a:hover { color: var(--accent-hover); text-decoration: underline; text-underline-offset: 2px; }
  code { font: 400 .91em/1.4 var(--font-mono); overflow-wrap: anywhere; word-break: break-word; }
  [data-article-body] code { -webkit-box-decoration-break: slice; box-decoration-break: slice; }
  .mention {
    font: 400 min(12px, .94em)/1.4 var(--font-mono);
    letter-spacing: normal;
    max-width: 100%;
    color: var(--ink-secondary);
    background: var(--bg-subtle);
    padding: 0 4px;
    border-radius: 4px;
    white-space: normal;
    vertical-align: baseline;
  }
  .heading .mention { vertical-align: 2px; }
  button { cursor: pointer; }
  button.mention:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .mention.channel { background: var(--accent-soft); color: var(--accent); }
  .spoiler, .revealed {
    display: inline;
    padding: 0 4px;
    border-radius: 4px;
    background: var(--bg-subtle);
    box-decoration-break: clone;
    -webkit-box-decoration-break: clone;
  }
  .spoiler { max-width: 100%; background: var(--ink-secondary); user-select: none; }
  .spoiler > span { visibility: hidden; }
  button.spoiler:hover { background: var(--ink-muted); }
  .heading { font-weight: 600; line-height: 1.35; letter-spacing: -.015em; }
  h1.heading { font-size: 1.38em; }
  h2.heading { font-size: 1.2em; }
  h3.heading { font-size: 1.06em; }
  .subtext { font-size: .9em; color: var(--ink-secondary); }
  blockquote {
    padding-left: 11px;
    border-left: 3px solid var(--border-strong);
    color: var(--ink-secondary);
  }
  hr { border: 0; border-top: 1px solid var(--border-subtle); }
  ul, ol { padding-left: 1.55em; }
  ul { list-style-type: disc; }
  ul ul { list-style-type: circle; }
  ul ul ul { list-style-type: square; }
  ol { list-style-type: decimal; }
  li > :is(ul, ol) { margin-top: 2px; }
  li::marker { color: var(--ink-secondary); font-variant-numeric: tabular-nums; }
  .task { list-style: none; position: relative; }
  .box {
    display: grid;
    place-items: center;
    position: absolute;
    left: -1.45em;
    top: .3em;
    width: 1em;
    height: 1em;
    border-radius: 3px;
    border: 1px solid var(--ink-muted);
  }
  .box.checked { background: var(--ink-secondary); border-color: var(--ink-secondary); color: var(--bg-canvas); }
  .compact { overflow: hidden; font-size: inherit; line-height: inherit; user-select: inherit; }
  .compact .heading { font-size: 1.1em; }
  .compact > :global(* + *) { margin-top: 3px; }

  [data-article-body] { font-size: 14.5px; line-height: 1.65; }
  [data-article-body="reader"] { font-size: 16px; line-height: 1.7; }
  [data-article-body="preview"] { font-size: 13px; line-height: 1.55; }
  [data-article-body] > :global(* + *), [data-article-body] blockquote > :global(* + *) { margin-top: 1em; }
  [data-article-body] :is(.details-body, .callout-body, dd) > :global(* + *) { margin-top: 0.75em; }
  [data-article-body] > .heading:not(:first-child) { margin-top: 1.6em; }
  [data-article-body] .heading { text-wrap: balance; }
  [data-article-body] .heading + :global(*) { margin-top: .5em; }
  [data-article-body] h1 { font-size: 1.36em; }
  [data-article-body] h2 { font-size: 1.22em; }
  [data-article-body] h3 { font-size: 1.1em; }
  [data-article-body] :is(h4, h5, h6) { font-size: 1em; }
  [data-article-body] li + li, [data-article-body] li > :is(ul, ol) { margin-top: .35em; }
  [data-article-body] blockquote { padding-left: 1em; }
  [data-article-body] a { text-underline-offset: .18em; text-decoration: underline; }

  .figure {
    display: inline-flex;
    max-width: 100%;
    gap: 6px;
    align-items: baseline;
    font-size: .9em;
  }
  .figure :global(svg) { flex: none; align-self: center; }
  .article-figure {
    margin-inline: 0;
    margin-bottom: 0;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    max-width: 100%;
  }
  .article-figure-capsule {
    width: 100%;
    align-items: stretch;
  }
  .article-capsule-skeleton {
    width: 100%;
    height: 160px;
    border-radius: var(--radius-card);
    border: 1px solid var(--border-hairline);
    background: var(--bg-subtle);
    opacity: 0.45;
  }
  .inline-capsule-wrap {
    display: block;
    width: 100%;
    margin: 6px 0;
  }
  .article-capsule-loading-inline {
    display: inline-block;
    width: 120px;
    height: 24px;
    border-radius: var(--radius-control);
    background: var(--bg-subtle);
    opacity: 0.5;
    vertical-align: middle;
  }
  [data-article-body] .article-figure:first-child {
    margin-top: 0;
  }
  .article-figure-frame, .inline-figure-frame {
    display: inline-flex;
    max-width: 100%;
    padding: 0;
    border-radius: var(--radius-card);
    border: 1px solid var(--border-subtle);
    overflow: hidden;
    background: transparent;
    cursor: zoom-in;
    transition: border-color 120ms ease;
  }
  .inline-figure-frame {
    margin: 6px 0;
    vertical-align: middle;
  }
  .article-figure-frame:hover, .inline-figure-frame:hover {
    border-color: var(--border-strong);
  }
  .article-figure-frame:focus-visible, .inline-figure-frame:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
  }
  .article-figure-frame.has-mat, .inline-figure-frame.has-mat {
    background: var(--figure-mat);
    padding: 10px;
  }
  .article-figure-frame img, .inline-figure-frame img {
    display: block;
    max-width: 100%;
    width: auto;
    height: auto;
    max-height: 460px;
    object-fit: contain;
  }
  [data-article-body="reader"] .article-figure-frame img,
  [data-article-body="reader"] .inline-figure-frame img {
    max-height: min(68vh, 620px);
  }
  .article-figure-frame.is-svg-unknown-size img {
    min-width: min(260px, 100%);
  }
  .article-figcaption {
    margin-top: 6px;
    font-size: 12px;
    line-height: 1.45;
    color: var(--ink-muted);
    max-width: 100%;
    overflow-wrap: anywhere;
  }
  [data-article-body] p:has(> .figure:only-child) + p:has(> em:only-child),
  [data-article-body] .article-figure + p:has(> em:only-child),
  [data-article-body] .article-omission + p:has(> em:only-child) {
    margin-top: .35em;
    color: var(--ink-muted);
    font-size: 12.5px;
    line-height: 1.45;
  }

  /* GFM Tables */
  .article-table-wrap {
    max-width: 100%;
    overflow-x: auto;
    overscroll-behavior-x: contain;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-card);
    background: var(--bg-canvas);
  }
  .article-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 13px;
    line-height: 1.45;
    overflow-wrap: normal;
  }
  .article-table th,
  .article-table td {
    padding: 8px 12px;
    text-align: left;
    vertical-align: top;
    border-bottom: 1px solid var(--border-hairline);
    font-variant-numeric: tabular-nums;
  }
  .article-table thead th {
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    font-weight: 500;
    border-bottom-color: var(--border-subtle);
    white-space: nowrap;
  }
  .article-table tbody tr:last-child td {
    border-bottom: 0;
  }
  .article-table td {
    color: var(--ink-primary);
  }

  /* Callouts / Admonitions */
  .article-callout {
    padding: 10px 14px;
    border-radius: var(--radius-card);
    border-left: 3px solid var(--accent);
    background: var(--accent-soft);
    color: var(--ink-primary);
  }
  .article-callout[data-callout-tone='warning'],
  .article-callout[data-callout-tone='important'] {
    border-left-color: var(--status-warn);
    background: var(--status-warn-soft);
  }
  .article-callout[data-callout-tone='caution'] {
    border-left-color: var(--status-danger);
    background: var(--status-danger-soft);
  }
  .callout-header {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: 12.5px;
    font-weight: 600;
    line-height: 1.35;
    color: var(--accent-hover-ink);
    margin-bottom: 4px;
  }
  .article-callout[data-callout-tone='warning'] .callout-header,
  .article-callout[data-callout-tone='important'] .callout-header {
    color: var(--status-warn-ink);
  }
  .article-callout[data-callout-tone='caution'] .callout-header {
    color: var(--status-danger-ink);
  }
  .callout-icon {
    display: inline-flex;
    align-items: center;
    flex: none;
  }
  .callout-body {
    font-size: 0.94em;
    line-height: 1.55;
  }

  /* Disclosures (<details> / <summary>) */
  .article-details {
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-card);
    background: var(--bg-canvas);
    overflow: hidden;
  }
  .article-details > summary {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 8px 12px;
    background: var(--bg-subtle);
    color: var(--ink-primary);
    font-size: 13.5px;
    font-weight: 500;
    line-height: 1.4;
    cursor: pointer;
    list-style: none;
    user-select: none;
    transition: background-color 110ms ease;
  }
  .article-details > summary::-webkit-details-marker {
    display: none;
  }
  .article-details > summary:hover {
    background: var(--bg-hover);
  }
  .details-chevron {
    display: inline-flex;
    color: var(--ink-muted);
    transition: transform 120ms ease;
  }
  .article-details[open] > summary .details-chevron {
    transform: rotate(90deg);
  }
  .details-body {
    padding: 12px 14px;
    border-top: 1px solid var(--border-hairline);
  }

  /* Definition Lists */
  .article-dl {
    margin-inline: 0;
    margin-bottom: 0;
  }
  [data-article-body] .article-dl:first-child {
    margin-top: 0;
  }
  .article-dl dt {
    font-weight: 600;
    color: var(--ink-primary);
    margin-top: 0.7em;
  }
  .article-dl dt:first-child {
    margin-top: 0;
  }
  .article-dl dd {
    margin: 0.2em 0 0 1.25em;
    color: var(--ink-secondary);
  }

  /* Footnotes */
  .footnote-ref {
    font-size: 0.74em;
    line-height: 0;
    font-variant-numeric: tabular-nums;
    margin-inline: 1px;
  }
  .footnote-ref button {
    padding: 0 3px;
    border-radius: var(--radius-micro);
    color: var(--accent);
    font-weight: 500;
    transition: background-color 110ms ease;
  }
  .footnote-ref button:hover {
    background: var(--accent-soft);
  }
  .article-footnotes {
    margin-top: 1.8em;
    padding-top: 1em;
    border-top: 1px solid var(--border-hairline);
    font-size: 13px;
    line-height: 1.55;
    color: var(--ink-secondary);
  }
  .article-footnotes ol {
    margin: 0;
    padding-left: 1.6em;
  }
  .article-footnotes li {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 8px;
    list-style-position: outside;
  }
  .footnote-body {
    min-width: 0;
    flex: 1;
  }
  .footnote-back {
    display: inline-flex;
    align-items: center;
    padding: 2px 4px;
    border-radius: var(--radius-micro);
    color: var(--ink-muted);
    flex: none;
    transition: background-color 110ms ease, color 110ms ease;
  }
  .footnote-back:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  /* Math */
  .article-math-block {
    position: relative;
    max-width: 100%;
    border-radius: var(--radius-card);
    background: var(--bg-subtle);
    box-shadow: inset 0 0 0 1px var(--border-hairline);
  }
  .article-math-scroll {
    padding: 12px 16px;
    overflow-x: auto;
    overscroll-behavior-x: contain;
    text-align: center;
    font-size: 1.05em;
  }
  .math-copy-btn {
    position: absolute;
    top: 6px;
    right: 6px;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 3px 6px;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font: 500 11px/1.2 var(--font-sans);
    opacity: 0;
    transition: opacity 110ms ease, color 110ms ease, border-color 110ms ease;
  }
  .article-math-block:hover .math-copy-btn,
  .article-math-block:focus-within .math-copy-btn {
    opacity: 1;
  }
  .math-copy-btn:hover {
    color: var(--ink-primary);
    border-color: var(--border-strong);
  }
  .article-math-inline {
    display: inline-block;
    vertical-align: baseline;
  }

  /* Calm Zero-Silent-Drop Omission Strip */
  .article-omission {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
    padding: 10px 14px;
    border-radius: var(--radius-card);
    border: 1px dashed var(--border-strong);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    font-size: 12.5px;
    line-height: 1.4;
  }
  .omission-main {
    display: flex;
    align-items: flex-start;
    gap: 9px;
    min-width: 0;
    flex: 1 1 220px;
  }
  .omission-main :global(.omission-icon) {
    color: var(--ink-muted);
    margin-top: 2px;
  }
  .omission-copy {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .omission-title {
    color: var(--ink-primary);
    font-weight: 500;
    overflow-wrap: anywhere;
  }
  .omission-reason {
    color: var(--ink-muted);
    font-size: 12px;
  }
  .omission-actions {
    display: flex;
    align-items: center;
    gap: 8px;
    flex: none;
  }
  .omission-action-btn {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 4px 8px;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 12px;
    font-weight: 500;
    transition: border-color 110ms ease, background-color 110ms ease;
  }
  .omission-action-btn:hover {
    border-color: var(--border-strong);
    background: var(--bg-hover);
  }
  .omission-link {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 12px;
    font-weight: 500;
    color: var(--accent);
    text-decoration: none;
    white-space: nowrap;
  }
  .omission-link:hover {
    color: var(--accent-hover);
    text-decoration: underline;
    text-underline-offset: 2px;
  }
  .article-omission-inline {
    display: inline-flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 5px 6px;
    max-width: 100%;
    padding: 3px 8px;
    margin: 1px 0;
    border-radius: var(--radius-control);
    border: 1px dashed var(--border-strong);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    font-size: 12px;
    line-height: 1.35;
    vertical-align: baseline;
  }
  .article-omission-inline :global(.omission-inline-icon) {
    color: var(--ink-muted);
    flex: none;
  }
  .omission-inline-label {
    color: var(--ink-primary);
    font-weight: 500;
    overflow-wrap: anywhere;
  }
  .omission-inline-reason {
    color: var(--ink-secondary);
    padding-left: 6px;
    border-left: 1px solid var(--border-subtle);
  }
  .omission-inline-action {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    padding: 1px 6px;
    border-radius: var(--radius-micro);
    border: 1px solid var(--border-subtle);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 11.5px;
    font-weight: 500;
    transition: border-color 110ms ease, background-color 110ms ease;
  }
  .omission-inline-action:hover {
    border-color: var(--border-strong);
    background: var(--bg-hover);
  }
  .omission-inline-link {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    font-size: 11.5px;
    font-weight: 500;
    color: var(--accent);
    text-decoration: none;
    white-space: nowrap;
  }
  .omission-inline-link:hover {
    color: var(--accent-hover);
    text-decoration: underline;
    text-underline-offset: 2px;
  }
</style>
