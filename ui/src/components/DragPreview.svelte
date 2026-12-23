<script lang="ts">
  import { onMount } from 'svelte';
  import {
    dragPreviewTransform,
    subscribeDragMotion,
    subscribeDragPreview,
    type DragPreviewState,
    type DragPreviewThumb
  } from '../lib/dragPreview';
  import Icon, { type IconName } from './Icon.svelte';

  let preview = $state.raw<DragPreviewState>({
    active: false,
    kind: 'item',
    title: '',
    x: 0,
    y: 0
  });

  const iconName = $derived.by((): IconName => {
    if (preview.icon) return preview.icon;
    if (preview.kind === 'tab') return 'link';
    if (preview.kind === 'group') return 'layers';
    if (preview.kind === 'file') return 'file-text';
    return 'grip';
  });

  const visualThumbs = $derived.by((): DragPreviewThumb[] => {
    if (preview.thumbs && preview.thumbs.length > 0) {
      return preview.thumbs.slice(0, 3);
    }
    if (preview.thumbUrl) {
      return [{ url: preview.thumbUrl, icon: iconName }];
    }
    return [];
  });

  const displayMode = $derived.by((): 'clump' | 'thumb' | 'card' => {
    const count = preview.count ?? visualThumbs.length;
    if (visualThumbs.length >= 2 || (count > 1 && visualThumbs.length >= 1)) {
      return 'clump';
    }
    if (visualThumbs.length === 1 && visualThumbs[0].url) {
      return 'thumb';
    }
    return 'card';
  });

  const clumpCards = $derived.by(() => {
    const src = visualThumbs.slice(0, 3);
    // Render back-to-front so index 0 (primary attachment) sits on top.
    const reversed = [...src].reverse();
    const total = reversed.length;
    return reversed.map((thumb, idx) => {
      const isFront = idx === total - 1;
      if (total === 1) {
        return { thumb, transform: 'translate3d(0px, 0px, 0) rotate(0deg)', z: 3 };
      }
      if (total === 2) {
        return {
          thumb,
          transform: isFront
            ? 'translate3d(4px, 0px, 0) rotate(1.5deg)'
            : 'translate3d(-6px, 3px, 0) rotate(-6.5deg)',
          z: idx + 1
        };
      }
      if (idx === 0) {
        return { thumb, transform: 'translate3d(-8px, 4px, 0) rotate(-7.5deg)', z: 1 };
      }
      if (idx === 1) {
        return { thumb, transform: 'translate3d(7px, 2px, 0) rotate(5.5deg)', z: 2 };
      }
      return { thumb, transform: 'translate3d(0px, 0px, 0) rotate(-0.5deg)', z: 3 };
    });
  });

  const subtitleClass = $derived(
    preview.subtitleTone === 'accent'
      ? 'text-[var(--accent-hover)] font-medium'
      : preview.subtitleTone === 'muted'
        ? 'text-[var(--ink-muted)]'
        : 'text-[var(--ink-secondary)]'
  );

  onMount(() => subscribeDragPreview(next => preview = next));

  function topLayer(node: HTMLElement) {
    let width = 0, height = 0, x = 0, y = 0, frame = 0;
    let vw = window.innerWidth, vh = window.innerHeight;
    function place() {
      node.style.transform = dragPreviewTransform(x, y, width, height, vw, vh);
    }
    function resize() {
      vw = window.innerWidth;
      vh = window.innerHeight;
      place();
    }
    const unsubscribe = subscribeDragMotion((left, top) => {
      x = left;
      y = top;
      if (!frame) frame = requestAnimationFrame(() => {
        frame = 0;
        place();
      });
    });
    place();
    const observer = new ResizeObserver(([entry]) => {
      width = entry.contentRect.width;
      height = entry.contentRect.height;
      place();
    });
    observer.observe(node);
    window.addEventListener('resize', resize);
    if (typeof node.showPopover === 'function') {
      try {
        node.showPopover();
      } catch {}
    }
    return {
      destroy() {
        cancelAnimationFrame(frame);
        observer.disconnect();
        window.removeEventListener('resize', resize);
        unsubscribe();
        if (typeof node.hidePopover === 'function') {
          try {
            node.hidePopover();
          } catch {}
        }
      }
    };
  }
</script>

{#if preview.active}
  <div
    popover="manual"
    use:topLayer
    data-wzyrm-part="drag-preview"
    data-drag-preview="true"
    data-drag-preview-mode={displayMode}
    aria-hidden="true"
    class="drag-preview-layer pointer-events-none fixed top-0 left-0 z-[999] will-change-transform select-none"
    data-drag-action={preview.subtitleTone === 'accent' ? 'active' : undefined}
  >
    {#if displayMode === 'clump'}
      <div class="flex flex-col items-start gap-1.5">
        <div class="relative w-[72px] h-[64px] ml-2 mt-1">
          {#each clumpCards as card, idx (idx)}
            <div
              class="absolute top-1 left-2 w-[56px] h-[56px] rounded-lg overflow-hidden border border-[var(--border-strong)] bg-[var(--bg-elevated)] flex items-center justify-center"
              style={`transform: ${card.transform}; z-index: ${card.z}; box-shadow: var(--shadow-toolbar);`}
            >
              {#if card.thumb.url}
                <img src={card.thumb.url} alt="" class="w-full h-full object-cover block" />
                {#if card.thumb.isVideo}
                  <div class="absolute inset-0 flex items-center justify-center bg-[var(--media-scrim)]">
                    <span class="w-5 h-5 rounded-full bg-[var(--media-badge-bg)] text-[var(--media-control-ink)] flex items-center justify-center">
                      <Icon name="play" size={9} />
                    </span>
                  </div>
                {/if}
              {:else}
                <div class="w-full h-full bg-[var(--bg-subtle)] flex items-center justify-center text-[var(--ink-secondary)]">
                  <Icon name={card.thumb.icon ?? iconName} size={18} />
                </div>
              {/if}
            </div>
          {/each}

          {#if (preview.count ?? visualThumbs.length) > 1}
            <span
              data-drag-preview-count
              class="absolute -top-1.5 -right-1 z-10 min-w-[20px] h-5 px-1.5 rounded-full bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] border border-[var(--bg-canvas)] font-mono-meta text-[10.5px] font-semibold flex items-center justify-center tabular-nums"
              style="box-shadow: var(--shadow-toolbar);"
            >
              {preview.count ?? visualThumbs.length}
            </span>
          {/if}
        </div>

        <div
          class="rounded-md bg-[var(--bg-elevated)] border border-[var(--border-strong)] px-2 py-1 max-w-[310px]"
          style="box-shadow: var(--shadow-toolbar);"
        >
          <div class="text-[11px] font-medium text-[var(--ink-primary)] truncate leading-tight">
            {preview.title}
          </div>
          {#if preview.subtitle}
            <div class={`drag-subtitle text-[11px] truncate mt-0.5 leading-tight ${subtitleClass}`}>
              {preview.subtitle}
            </div>
          {/if}
        </div>
      </div>
    {:else if displayMode === 'thumb'}
      {@const thumb = visualThumbs[0]}
      <div
        class="single rounded-lg overflow-hidden bg-[var(--bg-elevated)] border border-[var(--border-strong)] w-[132px]"
        style="box-shadow: var(--shadow-popover);"
      >
        <div class="relative w-full h-[80px] bg-[var(--bg-subtle)] overflow-hidden">
          <img src={thumb.url!} alt="" class="w-full h-full object-cover block" />
          {#if thumb.isVideo}
            <div class="absolute inset-0 flex items-center justify-center bg-[var(--media-scrim)]">
              <span class="w-6 h-6 rounded-full bg-[var(--media-badge-bg)] text-[var(--media-control-ink)] flex items-center justify-center">
                <Icon name="play" size={11} />
              </span>
            </div>
          {/if}
        </div>
        <div class="px-2 py-1.5 border-t border-[var(--border-hairline)]">
          <div class="text-[11px] font-medium text-[var(--ink-primary)] truncate leading-tight">
            {preview.title}
          </div>
          {#if preview.subtitle}
            <div class={`drag-subtitle text-[11px] truncate mt-0.5 leading-tight ${subtitleClass}`}>
              {preview.subtitle}
            </div>
          {/if}
        </div>
      </div>
    {:else}
      <div class="relative">
        {#if preview.count && preview.count > 1}
          <div
            class="absolute inset-0 translate-x-[4px] translate-y-[4px] rotate-[2deg] rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-subtle)]"
          ></div>
        {/if}
        <div
          class="relative rounded-lg bg-[var(--bg-elevated)] border border-[var(--border-strong)] px-2.5 py-1.5 flex items-center gap-2 max-w-[340px]"
          style="box-shadow: var(--shadow-popover);"
        >
          <div class="w-7 h-7 rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-secondary)] shrink-0">
            <Icon name={iconName} size={13} />
          </div>

          <div class="min-w-0 flex-1">
            <div class="text-[12px] font-medium text-[var(--ink-primary)] truncate leading-tight">
              {preview.title}
            </div>
            {#if preview.subtitle}
              <div class={`drag-subtitle text-[11px] truncate mt-0.5 leading-tight ${subtitleClass}`}>
                {preview.subtitle}
              </div>
            {/if}
          </div>

          {#if preview.count && preview.count > 1}
            <span
              data-drag-preview-count
              class="font-mono-meta text-[10.5px] font-medium px-1.5 py-0.5 rounded-full bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] shrink-0 tabular-nums"
            >
              {preview.count}
            </span>
          {/if}
        </div>
      </div>
    {/if}
  </div>
{/if}

<style>
  .drag-preview-layer {
    margin: 0;
    padding: 0;
    border: 0;
    background: transparent;
    color: inherit;
    overflow: visible;
    inset: auto;
    top: 0;
    left: 0;
  }
  [data-drag-action] .single { width: max-content; min-width: 132px; max-width: 310px; }
  [data-drag-action] .single img { position: absolute; inset: 0; }
  [data-drag-action] :global(.drag-subtitle) { font-weight: 500; font-size: 12px; }
  @media (prefers-reduced-motion: no-preference) {
    [data-drag-action] :global(.drag-subtitle), [data-drag-preview-count] {
      animation: settle 100ms ease-out;
    }
  }
  @keyframes settle {
    from { transform: translateY(2px); opacity: 0.8; }
    to { transform: translateY(0); opacity: 1; }
  }
</style>
