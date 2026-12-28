<script lang="ts">
  import { resolveAssetUrl } from '../lib/api';
  import { isMeaningfulFigureCaption, mediaNeedsMat } from '../lib/article';
  import type { CapsuleThemeOverride } from '../lib/articleCapsule';
  import { safeExternalLink } from '../lib/externalLink';
  import { escape, showDialog } from '../lib/focus';
  import type { ArticleVisualBundle, ArticleVisualCapsule, LinkMedia } from '../lib/types';
  import ArticleCapsule from './ArticleCapsule.svelte';
  import Icon from './Icon.svelte';

  export interface CapsuleZoomTarget {
    bundle: ArticleVisualBundle;
    css: string;
    capsule: ArticleVisualCapsule;
    media?: LinkMedia[];
  }

  let {
    media,
    capsuleView,
    alt = '',
    sourceUrl = '',
    onClose
  }: {
    media?: LinkMedia;
    capsuleView?: CapsuleZoomTarget;
    alt?: string;
    sourceUrl?: string;
    onClose: () => void;
  } = $props();

  let actualSize = $state(false);
  let naturalWidth = $state(0);
  let naturalHeight = $state(0);
  let matOverride = $state<'light' | 'dark' | null>(null);
  let capsuleTheme = $state<CapsuleThemeOverride>('auto');

  const isCapsule = $derived(Boolean(capsuleView));
  const src = $derived(media ? resolveAssetUrl(media.blob_url) : '');
  const isSvg = $derived(Boolean(media && media.mime_type === 'image/svg+xml'));
  const canToggleMat = $derived(Boolean(!isCapsule && media && (isSvg || media.transparent)));
  const recommendedMat = $derived<'light' | 'none'>(!isCapsule && media && mediaNeedsMat(media) ? 'light' : 'none');
  const activeMat = $derived<'light' | 'dark' | 'none'>(
    matOverride ?? recommendedMat
  );
  const showingNonRecommendedDarkMat = $derived(!isCapsule && recommendedMat === 'light' && activeMat === 'dark');
  const capsuleStageSurface = $derived<CapsuleThemeOverride>(capsuleTheme);

  $effect(() => {
    void media;
    void capsuleView;
    matOverride = null;
    capsuleTheme = 'auto';
    actualSize = false;
  });
  const effectiveAlt = $derived(alt || capsuleView?.capsule.alt || '');
  const title = $derived(isMeaningfulFigureCaption(effectiveAlt) ? effectiveAlt.trim() : isCapsule ? 'Diagram' : 'Figure');
  const dims = $derived.by(() => {
    const w = capsuleView ? (capsuleView.capsule.width || 0) : (media?.width || naturalWidth);
    const h = capsuleView ? (capsuleView.capsule.height || 0) : (media?.height || naturalHeight);
    return w > 0 && h > 0 ? `${w} × ${h}` : '';
  });
  const svgZoomStyle = $derived.by(() => {
    if (!actualSize || !isSvg || !media) return undefined;
    const baseW = media.width || naturalWidth || 720;
    const targetW = Math.min(1800, Math.max(baseW, Math.round(baseW * 1.75)));
    return `width: ${targetW}px; height: auto;`;
  });
  const safeSource = $derived(sourceUrl && safeExternalLink(sourceUrl) ? sourceUrl : '');

  function toggleMat() {
    matOverride = activeMat === 'dark' ? 'light' : 'dark';
  }

  function preventPullRefresh(node: HTMLDialogElement) {
    const controller = new AbortController();
    const { signal } = controller;
    let touchId: number | null = null;
    let startX = 0;
    let startY = 0;
    let prevented = false;

    node.addEventListener('touchstart', (event) => {
      if (event.touches.length !== 1 || !(event.target instanceof Element)) {
        touchId = null;
        prevented = false;
        return;
      }
      if ((actualSize || isCapsule) && event.target.closest('.stage')) {
        touchId = null;
        prevented = false;
        return;
      }
      const point = event.touches[0];
      touchId = point.identifier;
      startX = point.clientX;
      startY = point.clientY;
      prevented = false;
    }, { capture: true, passive: true, signal });

    node.addEventListener('touchmove', (event) => {
      if (touchId === null || event.touches.length !== 1) {
        touchId = null;
        prevented = false;
        return;
      }
      const point = Array.from(event.touches).find((t) => t.identifier === touchId);
      if (!point) return;
      if (event.cancelable && Math.hypot(point.clientX - startX, point.clientY - startY) >= 4) {
        prevented = true;
        event.preventDefault();
      }
    }, { capture: true, passive: false, signal });

    const clear = (event: TouchEvent) => {
      if (touchId === null) return;
      const point = Array.from(event.changedTouches).find((t) => t.identifier === touchId);
      const dragged = prevented && point ? Math.hypot(point.clientX - startX, point.clientY - startY) >= 8 : false;
      touchId = null;
      prevented = false;
      if (event.type === 'touchend' && dragged && event.cancelable) event.preventDefault();
    };
    node.addEventListener('touchend', clear, { capture: true, passive: false, signal });
    node.addEventListener('touchcancel', clear, { capture: true, signal });
    return () => controller.abort();
  }
</script>

<dialog
  class="figure-zoom-dialog"
  data-wzyrm-part="figure-zoom"
  use:showDialog={onClose}
  use:escape={onClose}
  {@attach preventPullRefresh}
  aria-label={title}
  oncancel={(e) => {
    e.preventDefault();
    onClose();
  }}
>
  <div class="shell">
    <header data-tauri-drag-region>
      <div class="title-group">
        <span class="title" title={effectiveAlt.trim() || undefined}>{title}</span>
        {#if dims}
          <span class="dims font-mono-meta">{dims}</span>
        {/if}
      </div>
      <div class="actions">
        {#if isCapsule}
          <div class="theme-segmented" role="group" aria-label="Diagram appearance" data-capsule-theme-toggle>
            <button
              type="button"
              aria-pressed={capsuleTheme === 'auto'}
              onclick={() => { capsuleTheme = 'auto'; }}
            >
              Auto
            </button>
            <button
              type="button"
              aria-pressed={capsuleTheme === 'light'}
              onclick={() => { capsuleTheme = 'light'; }}
            >
              Light
            </button>
            <button
              type="button"
              aria-pressed={capsuleTheme === 'dark'}
              onclick={() => { capsuleTheme = 'dark'; }}
            >
              Dark
            </button>
          </div>
        {:else if canToggleMat}
          <button
            type="button"
            class="action-btn"
            aria-pressed={activeMat === 'dark'}
            onclick={toggleMat}
            title={activeMat === 'dark' ? 'Switch backing to light mat' : 'Switch backing to dark mat'}
          >
            <Icon name={activeMat === 'dark' ? 'sun' : 'moon'} size={13} />
            <span>{activeMat === 'dark' ? 'Light mat' : 'Dark mat'}</span>
          </button>
        {/if}
        <button
          type="button"
          class="action-btn"
          aria-pressed={actualSize}
          onclick={() => { actualSize = !actualSize; }}
          title={actualSize ? 'Fit to window' : isSvg || isCapsule ? 'Zoom vector diagram' : 'View actual size'}
        >
          <Icon name={actualSize ? 'zoom-out' : 'zoom-in'} size={13} />
          <span>{actualSize ? 'Fit' : isSvg || isCapsule ? 'Zoom' : '100%'}</span>
        </button>
        {#if safeSource}
          <a
            href={safeSource}
            target="_blank"
            rel="noopener noreferrer"
            class="action-btn source-btn"
            aria-label="Open original image source"
            title="Open original image source"
          >
            <Icon name="external-link" size={12} />
            <span class="action-label-desktop">Source</span>
          </a>
        {/if}
        <button
          type="button"
          class="close-btn"
          aria-label="Close figure preview"
          data-shortcut="Esc"
          onclick={onClose}
        >
          <Icon name="x" size={15} />
        </button>
      </div>
    </header>

    {#if showingNonRecommendedDarkMat}
      <div class="mat-hint" role="status" data-figure-mat-hint>
        <div class="mat-hint-copy">
          <Icon name="info" size={13} class="mat-hint-icon" />
          <span>Dark mat can reduce contrast on dark-ink diagrams.</span>
        </div>
        <button
          type="button"
          class="mat-reset-btn"
          onclick={() => { matOverride = null; }}
        >
          <Icon name="sun" size={12} />
          <span>Use Light mat</span>
        </button>
      </div>
    {/if}

    <div class="stage" class:actual={actualSize}>
      {#if capsuleView}
        <div
          class="capsule-stage-frame"
          class:surface-light={capsuleStageSurface === 'light'}
          class:surface-dark={capsuleStageSurface === 'dark'}
          class:actual={actualSize}
          data-capsule-stage-surface={capsuleStageSurface}
        >
          <ArticleCapsule
            bundle={capsuleView.bundle}
            css={capsuleView.css}
            capsule={capsuleView.capsule}
            media={capsuleView.media}
            alt={effectiveAlt}
            zoomMode={true}
            zoomScale={actualSize ? 1.5 : 1}
            themeOverride={capsuleTheme}
          />
        </div>
      {:else if media}
        <button
          type="button"
          class="stage-frame"
          class:has-mat={activeMat === 'light'}
          class:has-dark-mat={activeMat === 'dark'}
          class:actual={actualSize}
          onclick={() => { actualSize = !actualSize; }}
          aria-label={actualSize ? 'Fit image to window' : 'Zoom image'}
        >
          <img
            {src}
            alt={alt || ''}
            style={svgZoomStyle}
            draggable="false"
            onload={(e) => {
              const el = e.currentTarget as HTMLImageElement;
              naturalWidth = el.naturalWidth;
              naturalHeight = el.naturalHeight;
            }}
          />
        </button>
      {/if}
    </div>
  </div>
</dialog>

<style>
  dialog.figure-zoom-dialog {
    margin: auto;
    padding: 0;
    background: var(--bg-elevated);
    color: var(--ink-primary);
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-overlay);
    box-shadow: var(--shadow-popover);
    max-width: min(1180px, 94vw);
    max-height: 92vh;
    width: fit-content;
    overflow: hidden;
    overscroll-behavior: none;
  }
  dialog.figure-zoom-dialog::backdrop {
    background: var(--bg-overlay);
    overscroll-behavior: none;
  }
  .shell {
    display: flex;
    flex-direction: column;
    max-width: min(1180px, 94vw);
    max-height: 92vh;
    min-width: min(300px, 90vw);
    width: 100%;
    box-sizing: border-box;
    overscroll-behavior: none;
  }
  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px 10px;
    flex-wrap: wrap;
    min-height: 44px;
    padding: 6px 10px 6px 14px;
    border-bottom: 1px solid var(--border-hairline);
    flex: none;
    min-width: 0;
    box-sizing: border-box;
    overscroll-behavior: none;
    touch-action: none;
  }
  .title-group {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
    flex: 1 1 120px;
  }
  .title {
    font-size: 13px;
    font-weight: 500;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .dims {
    font-size: 11px;
    color: var(--ink-muted);
    flex: none;
  }
  .actions {
    display: flex;
    align-items: center;
    gap: 5px;
    flex: 0 1 auto;
    flex-wrap: wrap;
    justify-content: flex-end;
    margin-left: auto;
    max-width: 100%;
  }
  .action-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 26px;
    padding: 0 9px;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
    cursor: pointer;
    text-decoration: none;
    transition: border-color 120ms, color 120ms, background-color 120ms;
  }
  .action-btn:hover {
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }
  .action-btn[aria-pressed='true'] {
    border-color: var(--accent-border);
    background: var(--accent-soft);
    color: var(--accent);
  }
  .theme-segmented {
    display: inline-flex;
    align-items: center;
    padding: 1px;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-subtle);
  }
  .theme-segmented button {
    height: 22px;
    padding: 0 7px;
    border-radius: calc(var(--radius-control) - 2px);
    color: var(--ink-secondary);
    font-size: 11.5px;
    font-weight: 500;
    cursor: pointer;
    transition: background-color 110ms ease, color 110ms ease;
  }
  .theme-segmented button:hover {
    color: var(--ink-primary);
  }
  .theme-segmented button[aria-pressed='true'] {
    background: var(--bg-canvas);
    color: var(--ink-primary);
  }
  .close-btn {
    display: grid;
    place-items: center;
    width: 28px;
    height: 28px;
    border-radius: var(--radius-control);
    color: var(--ink-muted);
    cursor: pointer;
    transition: background-color 120ms, color 120ms;
  }
  .close-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }
  .mat-hint {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
    padding: 6px 14px;
    border-bottom: 1px solid var(--border-hairline);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    font-size: 12px;
    line-height: 1.35;
    flex: none;
    overscroll-behavior: none;
  }
  .mat-hint-copy {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    min-width: 0;
  }
  .mat-hint-copy :global(.mat-hint-icon) {
    color: var(--ink-muted);
    flex: none;
  }
  .mat-reset-btn {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 24px;
    padding: 0 8px;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 11.5px;
    font-weight: 500;
    cursor: pointer;
    white-space: nowrap;
    transition: border-color 120ms, background-color 120ms;
  }
  .mat-reset-btn:hover {
    border-color: var(--border-strong);
    background: var(--bg-hover);
  }
  .stage {
    flex: 1;
    min-height: 0;
    overflow: auto;
    overscroll-behavior: none;
    touch-action: none;
    display: grid;
    place-items: center;
    padding: 16px;
    background: var(--bg-canvas);
  }
  .stage.actual,
  .stage:has(.capsule-stage-frame) {
    overscroll-behavior: contain;
    touch-action: pan-x pan-y;
  }
  .stage.actual {
    place-items: start;
  }
  .stage-frame {
    display: inline-flex;
    padding: 0;
    margin: auto;
    border-radius: var(--radius-card);
    border: 1px solid var(--border-subtle);
    overflow: hidden;
    cursor: zoom-in;
    background: transparent;
  }
  .stage-frame.actual {
    cursor: zoom-out;
  }
  .stage-frame.has-mat {
    background: var(--figure-mat);
    padding: 14px;
  }
  .stage-frame.has-dark-mat {
    background: var(--bg-media);
    padding: 14px;
  }
  .stage-frame img {
    display: block;
    max-width: min(1100px, calc(94vw - 48px));
    max-height: calc(92vh - 96px);
    width: auto;
    height: auto;
    object-fit: contain;
  }
  .stage-frame.actual img {
    max-width: none;
    max-height: none;
  }
  .capsule-stage-frame {
    width: min(860px, calc(94vw - 64px));
    max-width: 100%;
    padding: 16px;
    box-sizing: border-box;
    border-radius: var(--radius-card);
    border: 1px solid var(--border-subtle);
    background: transparent;
  }
  .capsule-stage-frame.actual {
    width: max-content;
    min-width: min(860px, calc(94vw - 64px));
    max-width: none;
  }
  .capsule-stage-frame.surface-light {
    background: var(--media-light);
    color-scheme: light;
  }
  .capsule-stage-frame.surface-dark {
    background: var(--bg-media);
    color-scheme: dark;
  }
  @media (max-width: 480px) {
    header {
      padding: 6px 8px 6px 10px;
      gap: 6px;
    }
    .stage {
      padding: 10px;
    }
    .capsule-stage-frame {
      padding: 10px;
    }
    .dims,
    .action-label-desktop {
      display: none;
    }
    .action-btn {
      padding: 0 7px;
      font-size: 11.5px;
    }
    .source-btn {
      width: 26px;
      padding: 0;
      justify-content: center;
    }
    .theme-segmented button {
      padding: 0 5px;
      font-size: 11px;
    }
  }
</style>
