<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import {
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

  let cardEl: HTMLDivElement | undefined = $state();
  let targetX = 0;
  let targetY = 0;
  let curX = 0;
  let curY = 0;
  let rot = 0;
  let rafId = 0;
  let wasActive = false;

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
      ? 'text-[var(--accent)] font-medium'
      : preview.subtitleTone === 'muted'
        ? 'text-[var(--ink-faint)]'
        : 'text-[var(--ink-muted)]'
  );

  function prefersReducedMotion(): boolean {
    return typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  }

  function step() {
    if (!preview.active) {
      rafId = 0;
      return;
    }

    if (prefersReducedMotion()) {
      curX = targetX;
      curY = targetY;
      rot = 0;
    } else {
      const dx = targetX - curX;
      const dy = targetY - curY;
      curX += dx * 0.28;
      curY += dy * 0.28;
      const targetRot = Math.max(-4, Math.min(4, dx * 0.16));
      rot += (targetRot - rot) * 0.26;
    }

    if (cardEl) {
      cardEl.style.transform = `translate3d(${(curX + 14).toFixed(1)}px, ${(curY + 14).toFixed(1)}px, 0) rotate(${rot.toFixed(2)}deg)`;
    }

    rafId = requestAnimationFrame(step);
  }

  function ensureLoop() {
    if (!rafId && preview.active) {
      rafId = requestAnimationFrame(step);
    }
  }

  onMount(() => {
    const unsub = subscribeDragPreview((next) => {
      preview = next;
      targetX = next.x;
      targetY = next.y;
      if (next.active && !wasActive) {
        curX = next.x;
        curY = next.y;
        rot = 0;
        wasActive = true;
        ensureLoop();
      } else if (!next.active) {
        wasActive = false;
        if (rafId) {
          cancelAnimationFrame(rafId);
          rafId = 0;
        }
      }
    });

    return () => {
      unsub();
      if (rafId) cancelAnimationFrame(rafId);
    };
  });

  onDestroy(() => {
    if (rafId) cancelAnimationFrame(rafId);
  });
</script>

{#if preview.active}
  <div
    bind:this={cardEl}
    data-drag-preview="true"
    data-drag-preview-mode={displayMode}
    aria-hidden="true"
    class="pointer-events-none fixed top-0 left-0 z-[999] will-change-transform select-none"
    style={`transform: translate3d(${preview.x + 14}px, ${preview.y + 14}px, 0);`}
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
          class="rounded-md bg-[var(--bg-elevated)]/95 border border-[var(--border-strong)] px-2 py-1 max-w-[210px]"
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
