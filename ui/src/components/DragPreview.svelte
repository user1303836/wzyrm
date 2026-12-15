<script lang="ts">
  import { onMount } from 'svelte';
  import {
    advanceDragPreview,
    subscribeDragPreview,
    type DragPreviewState,
    type DragPreviewThumb
  } from '../lib/dragPreview';
  import Icon, { type IconName } from './Icon.svelte';

  let preview = $state<DragPreviewState>({
    active: false,
    kind: 'item',
    title: '',
    x: 0,
    y: 0
  });

  let pose = $state.raw({ x: 0, y: 0, rotation: 0 });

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

  onMount(() => {
    const reduced = window.matchMedia('(prefers-reduced-motion: reduce)');
    let frame = 0;
    let last = 0;

    function step(now: number) {
      pose = advanceDragPreview(pose, preview, now - last);
      last = Math.max(last, now);
      frame = requestAnimationFrame(step);
    }

    function reset() {
      cancelAnimationFrame(frame);
      if (!preview.active) return;
      pose = { x: preview.x, y: preview.y, rotation: 0 };
      last = performance.now();
      if (!reduced.matches) frame = requestAnimationFrame(step);
    }

    const unsubscribe = subscribeDragPreview((next) => {
      const changed = next.active !== preview.active;
      preview = next;
      if (changed || reduced.matches) reset();
    });
    reduced.addEventListener('change', reset);
    return () => {
      unsubscribe();
      reduced.removeEventListener('change', reset);
      cancelAnimationFrame(frame);
    };
  });
  function topLayer(node: HTMLElement) {
    if (typeof node.showPopover === 'function') {
      try {
        node.showPopover();
      } catch {}
    }
    return {
      destroy() {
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
    data-drag-preview="true"
    data-drag-preview-mode={displayMode}
    aria-hidden="true"
    class="drag-preview-layer pointer-events-none fixed top-0 left-0 z-[999] will-change-transform select-none"
    style={`transform: translate3d(${(pose.x + 14).toFixed(1)}px, ${(pose.y + 14).toFixed(1)}px, 0) rotate(${pose.rotation.toFixed(2)}deg);`}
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
                  <div class="absolute inset-0 flex items-center justify-center bg-black/20">
                    <span class="w-5 h-5 rounded-full bg-black/70 text-white flex items-center justify-center">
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
          class="rounded-md bg-[var(--bg-elevated)] border border-[var(--border-strong)] px-2 py-1 max-w-[210px]"
          style="box-shadow: var(--shadow-toolbar);"
        >
          <div class="text-[11px] font-medium text-[var(--ink-primary)] truncate leading-tight">
            {preview.title}
          </div>
          {#if preview.subtitle}
            <div class={`font-mono-meta text-[10px] truncate mt-0.5 leading-tight ${subtitleClass}`}>
              {preview.subtitle}
            </div>
          {/if}
        </div>
      </div>
    {:else if displayMode === 'thumb'}
      {@const thumb = visualThumbs[0]}
      <div
        class="rounded-lg overflow-hidden bg-[var(--bg-elevated)] border border-[var(--border-strong)] w-[132px]"
        style="box-shadow: var(--shadow-popover);"
      >
        <div class="relative w-full h-[80px] bg-[var(--bg-subtle)] overflow-hidden">
          <img src={thumb.url!} alt="" class="w-full h-full object-cover block" />
          {#if thumb.isVideo}
            <div class="absolute inset-0 flex items-center justify-center bg-black/20">
              <span class="w-6 h-6 rounded-full bg-black/70 text-white flex items-center justify-center">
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
            <div class={`font-mono-meta text-[10px] truncate mt-0.5 leading-tight ${subtitleClass}`}>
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
          class="relative rounded-lg bg-[var(--bg-elevated)] border border-[var(--border-strong)] px-2.5 py-1.5 flex items-center gap-2 max-w-[240px]"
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
              <div class={`font-mono-meta text-[10px] truncate mt-0.5 leading-tight ${subtitleClass}`}>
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
</style>
