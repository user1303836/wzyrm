<script lang="ts">
  import { onMount } from 'svelte';
  import {
    CAPSULE_MAX_INLINE_HEIGHT,
    CAPSULE_MAX_ZOOM_HEIGHT,
    CAPSULE_SRCDOC,
    applyCapsuleThemeToSkeleton,
    captureCapsuleSkeleton,
    detectCapsuleAdaptMode,
    measureCapsuleLayout,
    mountCapsuleContent,
    resolveAppAppearance,
    resolveCapsuleAssets,
    type CapsuleAdaptMode,
    type CapsuleAppearance,
    type CapsuleSkeleton,
    type CapsuleThemeOverride
  } from '../lib/articleCapsule';
  import { isMeaningfulFigureCaption } from '../lib/article';
  import type { ArticleVisualBundle, ArticleVisualCapsule, LinkMedia } from '../lib/types';
  import Icon from './Icon.svelte';

  let {
    bundle,
    css = '',
    capsule,
    media,
    alt = '',
    zoomMode = false,
    zoomScale = 1,
    themeOverride = 'auto',
    onZoom,
    onError
  }: {
    bundle: ArticleVisualBundle;
    css?: string;
    capsule: ArticleVisualCapsule;
    media?: LinkMedia[];
    alt?: string;
    zoomMode?: boolean;
    zoomScale?: number;
    themeOverride?: CapsuleThemeOverride;
    onZoom?: () => void;
    onError?: () => void;
  } = $props();

  let stageEl = $state<HTMLDivElement>();
  let iframeEl = $state<HTMLIFrameElement>();
  let visible = $state(false);
  let ready = $state(false);
  let emptyRender = $state(false);
  let measuredHeight = $state(0);
  let measuredWidth = $state(0);
  let appAppearance = $state<CapsuleAppearance>(resolveAppAppearance());
  let adaptMode = $state<CapsuleAdaptMode>('none');

  const effectiveAppearance = $derived<CapsuleAppearance>(
    themeOverride === 'auto' ? appAppearance : themeOverride
  );
  const maxHeight = $derived(zoomMode ? CAPSULE_MAX_ZOOM_HEIGHT : CAPSULE_MAX_INLINE_HEIGHT);
  const estimatedHeight = $derived.by(() => {
    if (capsule.height && capsule.height > 0) {
      return Math.max(48, Math.min(maxHeight, Math.round(capsule.height)));
    }
    return zoomMode ? 320 : 160;
  });
  const displayHeight = $derived(measuredHeight > 0 ? measuredHeight : estimatedHeight);
  const zoomLabel = $derived(
    isMeaningfulFigureCaption(alt || capsule.alt) ? `Inspect ${(alt || capsule.alt || '').trim()}` : 'Inspect diagram'
  );

  let skeleton: CapsuleSkeleton | null = null;
  let innerEl: HTMLElement | null = null;
  let rootEl: Element | null = null;
  let mediaSnapshots = new WeakMap<CSSMediaRule, string>();
  let rafId = 0;
  let mountGeneration = 0;
  let lastHydratedKey = '';
  let fitBaseWidth = 0;
  let consecutiveMeasures = 0;
  let lastMeasureAt = 0;
  let hostObserver: ResizeObserver | null = null;
  let childObserver: ResizeObserver | null = null;

  const hydrateKey = $derived.by(() => {
    const assetUrls = (media ?? []).map((m) => `${m.url}:${m.blob_url}`).join(',');
    return `${capsule.id}|${css.length}|${capsule.html?.length ?? 0}|${capsule.root ? 'ast' : 'html'}|${assetUrls}`;
  });

  function scheduleMeasure() {
    if (rafId || !skeleton || !innerEl || !stageEl) return;
    rafId = requestAnimationFrame(() => {
      rafId = 0;
      if (!skeleton || !innerEl || !stageEl) return;
      const now = performance.now();
      if (now - lastMeasureAt < 40) {
        consecutiveMeasures += 1;
        if (consecutiveMeasures > 8) return;
      } else {
        consecutiveMeasures = 0;
      }
      lastMeasureAt = now;

      let layoutW: number;
      if (zoomMode && zoomScale > 1) {
        if (fitBaseWidth <= 0) {
          fitBaseWidth = Math.min(820, Math.max(240, iframeEl?.clientWidth || stageEl.clientWidth || 620));
        }
        layoutW = fitBaseWidth;
      } else {
        const rawW = iframeEl?.clientWidth || (zoomMode ? stageEl.clientWidth : Math.max(120, stageEl.clientWidth - 28));
        layoutW = rawW || 620;
        if (zoomMode) fitBaseWidth = Math.min(820, Math.max(240, layoutW));
      }

      const measured = measureCapsuleLayout(skeleton, innerEl, rootEl, layoutW, maxHeight, zoomMode ? zoomScale : 1);
      if (measured.empty) {
        emptyRender = true;
        measuredHeight = 0;
        measuredWidth = 0;
        onError?.();
        return;
      }
      emptyRender = false;
      if (Math.abs(measured.height - measuredHeight) >= 1) {
        measuredHeight = measured.height;
      }
      const needsExplicitWidth = (zoomMode && zoomScale > 1) || measured.width > layoutW + 2;
      if (needsExplicitWidth) {
        if (Math.abs(measured.width - measuredWidth) >= 1) {
          measuredWidth = measured.width;
        }
      } else if (measuredWidth !== 0) {
        measuredWidth = 0;
      }
    });
  }

  function disconnectObservers() {
    if (rafId) {
      cancelAnimationFrame(rafId);
      rafId = 0;
    }
    hostObserver?.disconnect();
    hostObserver = null;
    childObserver?.disconnect();
    childObserver = null;
  }

  function syncThemeAndContrast() {
    if (!skeleton) return;
    const targetApp = effectiveAppearance;
    // First apply target theme with adaptMode='none' so we probe true site rendering.
    applyCapsuleThemeToSkeleton(skeleton, bundle, targetApp, mediaSnapshots, 'none');
    const nextAdapt: CapsuleAdaptMode =
      themeOverride === 'auto'
        ? detectCapsuleAdaptMode(skeleton, rootEl, bundle, capsule, targetApp)
        : 'none';
    adaptMode = nextAdapt;
    if (nextAdapt !== 'none') {
      applyCapsuleThemeToSkeleton(skeleton, bundle, targetApp, mediaSnapshots, nextAdapt);
    }
    scheduleMeasure();
  }

  async function hydrateIframe() {
    const frame = iframeEl;
    if (!frame) return;
    const gen = ++mountGeneration;

    let doc: Document | null = null;
    try {
      doc = frame.contentDocument;
    } catch {
      doc = null;
    }
    if (!doc) {
      onError?.();
      return;
    }

    const skel = captureCapsuleSkeleton(doc);
    if (!skel) {
      onError?.();
      return;
    }

    const resolvedAssets = await resolveCapsuleAssets(capsule, media);
    if (gen !== mountGeneration || iframeEl !== frame) return;

    skeleton = skel;
    mediaSnapshots = new WeakMap<CSSMediaRule, string>();
    skel.siteStyleEl.textContent = css;

    const mounted = mountCapsuleContent(skel, capsule, resolvedAssets);
    innerEl = mounted.innerEl;
    rootEl = mounted.rootEl;

    disconnectObservers();
    syncThemeAndContrast();

    if (typeof ResizeObserver !== 'undefined') {
      if (stageEl) {
        hostObserver = new ResizeObserver(() => scheduleMeasure());
        hostObserver.observe(stageEl);
      }
      childObserver = new ResizeObserver(() => scheduleMeasure());
      childObserver.observe(innerEl);
      if (rootEl) childObserver.observe(rootEl);
    }

    // Re-measure after any embedded raster images decode.
    if (rootEl) {
      const imgs = Element.prototype.querySelectorAll.call(rootEl, 'img');
      for (let i = 0; i < imgs.length; i++) {
        imgs[i].addEventListener('load', scheduleMeasure, { once: true });
      }
    }

    ready = true;
    lastHydratedKey = hydrateKey;
    scheduleMeasure();
  }

  onMount(() => {
    const syncApp = () => {
      appAppearance = resolveAppAppearance();
    };
    const onThemeChanged = (ev: Event) => {
      const detail = (ev as CustomEvent<{ resolved?: string }>).detail;
      appAppearance = resolveAppAppearance(detail?.resolved);
    };
    syncApp();
    window.addEventListener('wzyrm-theme-changed', onThemeChanged);

    let io: IntersectionObserver | null = null;
    if (zoomMode || typeof IntersectionObserver === 'undefined') {
      visible = true;
    } else if (stageEl) {
      io = new IntersectionObserver(
        (entries) => {
          if (entries.some((entry) => entry.isIntersecting)) {
            visible = true;
            io?.disconnect();
            io = null;
          }
        },
        { rootMargin: '600px 0px' }
      );
      io.observe(stageEl);
    } else {
      visible = true;
    }

    return () => {
      window.removeEventListener('wzyrm-theme-changed', onThemeChanged);
      io?.disconnect();
      disconnectObservers();
      mountGeneration += 1;
      skeleton = null;
      innerEl = null;
      rootEl = null;
    };
  });

  // React cleanly to live theme switches and ZoomModal appearance/zoom changes.
  $effect(() => {
    void effectiveAppearance;
    void themeOverride;
    const scale = zoomScale;
    if (!zoomMode || scale <= 1) {
      measuredWidth = 0;
    }
    if (skeleton && ready) {
      syncThemeAndContrast();
    }
  });

  // Re-hydrate only if capsule payload, stylesheet, or media actually changes in place.
  $effect(() => {
    const key = hydrateKey;
    if (visible && iframeEl && skeleton && key !== lastHydratedKey) {
      void hydrateIframe();
    }
  });
</script>

{#if !emptyRender}
<div
  bind:this={stageEl}
  class="capsule-shell"
  class:is-zoom={zoomMode}
  class:has-scroll-x={!zoomMode && measuredWidth > 0}
  class:is-ready={ready}
  class:has-dark-backdrop={adaptMode === 'dark-backdrop'}
  data-article-capsule={capsule.id}
  data-capsule-kind={capsule.kind || 'diagram'}
  data-capsule-adapt={adaptMode}
  data-search-ignore
  style:width={zoomMode && measuredWidth > 0 ? `${measuredWidth}px` : undefined}
>
  {#if visible}
    <iframe
      bind:this={iframeEl}
      class="capsule-frame"
      class:is-interactive={zoomMode}
      title={alt || capsule.alt || 'Archived figure'}
      sandbox="allow-same-origin"
      srcdoc={CAPSULE_SRCDOC}
      referrerpolicy="no-referrer"
      inert={!zoomMode}
      tabindex="-1"
      style:width={measuredWidth > 0 ? `${measuredWidth}px` : undefined}
      style:height={`${displayHeight}px`}
      style:color-scheme={effectiveAppearance}
      onload={() => {
        void hydrateIframe();
      }}
    ></iframe>
  {:else}
    <div class="capsule-placeholder" style:height={`${displayHeight}px`} aria-hidden="true"></div>
  {/if}

  {#if !zoomMode && onZoom}
    <button
      type="button"
      class="capsule-zoom-overlay"
      aria-label={zoomLabel}
      onclick={onZoom}
    >
      <span class="capsule-zoom-badge" aria-hidden="true">
        <Icon name="zoom-in" size={12} />
      </span>
    </button>
  {/if}
</div>
{/if}

<style>
  .capsule-shell {
    position: relative;
    width: 100%;
    max-width: 100%;
    padding: 12px 14px;
    border-radius: var(--radius-card);
    border: 1px solid var(--border-hairline);
    background: transparent;
    overflow: hidden;
    transition: border-color 120ms ease, background-color 120ms ease;
  }
  .capsule-shell:hover,
  .capsule-shell:focus-within {
    border-color: var(--border-subtle);
  }
  .capsule-shell.has-dark-backdrop {
    background: var(--bg-media);
    border-color: var(--border-subtle);
  }
  .capsule-shell.has-scroll-x {
    overflow-x: auto;
  }
  .capsule-shell.is-zoom {
    border: 0;
    padding: 0;
    border-radius: 0;
    max-width: none;
    overflow: visible;
  }
  .capsule-frame {
    display: block;
    width: 100%;
    border: 0;
    background: transparent;
    pointer-events: none;
    opacity: 0;
    transition: opacity 110ms ease;
  }
  .capsule-shell.is-ready .capsule-frame {
    opacity: 1;
  }
  .capsule-frame.is-interactive {
    pointer-events: auto;
  }
  .capsule-placeholder {
    width: 100%;
    border-radius: var(--radius-control);
    background: var(--bg-subtle);
    opacity: 0.45;
  }
  .capsule-zoom-overlay {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    padding: 0;
    margin: 0;
    border: 0;
    background: transparent;
    cursor: zoom-in;
    display: flex;
    align-items: flex-start;
    justify-content: flex-end;
  }
  .capsule-zoom-overlay:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
    border-radius: var(--radius-card);
  }
  .capsule-zoom-badge {
    margin: 8px;
    width: 24px;
    height: 24px;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-elevated);
    color: var(--ink-secondary);
    display: grid;
    place-items: center;
    opacity: 0;
    transition: opacity 110ms ease, color 110ms ease, border-color 110ms ease;
  }
  .capsule-shell:hover .capsule-zoom-badge,
  .capsule-zoom-overlay:focus-visible .capsule-zoom-badge {
    opacity: 1;
  }
  .capsule-zoom-overlay:hover .capsule-zoom-badge {
    color: var(--ink-primary);
    border-color: var(--border-strong);
  }
</style>
