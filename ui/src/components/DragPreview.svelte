<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { subscribeDragPreview, type DragPreviewState } from '../lib/dragPreview';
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
      const targetRot = Math.max(-3.5, Math.min(3.5, dx * 0.15));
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
    aria-hidden="true"
    class="pointer-events-none fixed top-0 left-0 z-[999] will-change-transform select-none"
    style={`transform: translate3d(${preview.x + 14}px, ${preview.y + 14}px, 0);`}
  >
    <div class="relative">
      {#if preview.count && preview.count > 1}
        <div
          class="absolute inset-0 translate-x-[3px] translate-y-[3px] rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-subtle)]"
        ></div>
      {/if}
      <div
        class="relative rounded-lg bg-[var(--bg-elevated)] border border-[var(--border-strong)] px-2.5 py-1.5 flex items-center gap-2 max-w-[240px]"
        style="box-shadow: var(--shadow-popover);"
      >
        {#if preview.thumbUrl}
          <img
            src={preview.thumbUrl}
            alt=""
            class="w-7 h-7 rounded-sm object-cover shrink-0 border border-[var(--border-hairline)] bg-[var(--bg-subtle)]"
          />
        {:else}
          <div class="w-7 h-7 rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-secondary)] shrink-0">
            <Icon name={iconName} size={13} />
          </div>
        {/if}

        <div class="min-w-0 flex-1">
          <div class="text-[12px] font-medium text-[var(--ink-primary)] truncate leading-tight">
            {preview.title}
          </div>
          {#if preview.subtitle}
            <div class="font-mono-meta text-[10px] text-[var(--ink-muted)] truncate mt-0.5 leading-tight">
              {preview.subtitle}
            </div>
          {/if}
        </div>

        {#if preview.count && preview.count > 1}
          <span class="font-mono-meta text-[10.5px] font-medium px-1.5 py-0.5 rounded-sm bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] shrink-0 tabular-nums">
            {preview.count}
          </span>
        {/if}
      </div>
    </div>
  </div>
{/if}
