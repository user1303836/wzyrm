<script lang="ts">
  import { devicePixelRatio } from 'svelte/reactivity/window';
  import { timelineIndex } from '../lib/contactSheet';

  let { groups, scroller, height }: {
    groups: { key: string; label: string; top: number }[];
    scroller: HTMLElement;
    height: number;
  } = $props();

  let rail: HTMLDivElement;
  let cursor = $state<number | null>(null);
  let dragging = $state<number | null>(null);
  let scrollTop = $state(0);
  let keyboardDate = $state<string | null>(null);
  const tops = $derived(groups.map(group => group.top));
  const extent = $derived(tops.at(-1) || 1);
  const railHeight = $derived(height - 32);
  const ratio = $derived(devicePixelRatio.current || 1);
  const active = $derived.by(() => {
    if (scrollTop > 0 && scrollTop >= scroller.scrollHeight - scroller.clientHeight - 1) {
      // Several short days can share the same clamped scroll position.
      const i = keyboardDate === null ? -1 : groups.findIndex(group => group.key === keyboardDate);
      return i >= 0 && tops[i] >= scrollTop - 1 ? i : groups.length - 1;
    }
    return tops.reduce((i, top, j) => top <= scrollTop + 1 ? j : i, 0);
  });
  const index = $derived(cursor === null ? active : timelineIndex(tops, cursor));

  $effect(() => {
    scrollTop = scroller.scrollTop;
    const update = () => {
      if (scrollTop !== scroller.scrollTop) keyboardDate = null;
      scrollTop = scroller.scrollTop;
    };
    scroller.addEventListener('scroll', update, { passive: true });
    return () => scroller.removeEventListener('scroll', update);
  });

  function jump(to: number, smooth = true) {
    const animate = smooth && !matchMedia('(prefers-reduced-motion: reduce)').matches;
    scroller.scrollTo({ top: groups[to].top, behavior: animate ? 'smooth' : 'instant' });
  }

  let hoverTimer: ReturnType<typeof setTimeout> | undefined;
  $effect(() => () => clearTimeout(hoverTimer));

  function point(e: PointerEvent) {
    clearTimeout(hoverTimer);
    keyboardDate = null;
    const rect = rail.getBoundingClientRect();
    cursor = Math.max(0, Math.min(1, (e.clientY - rect.top) / rect.height));
    if (e.pointerId === dragging) jump(index, false);
    else if (!e.buttons && e.pointerType === 'mouse' && index !== active) {
      hoverTimer = setTimeout(() => jump(index), 140);
    }
  }

  function keydown(e: KeyboardEvent) {
    if (e.altKey || e.ctrlKey || e.metaKey) return;
    const last = groups.length - 1;
    let next = active;
    if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = last;
    else if (e.key === 'ArrowUp') next = Math.max(0, active - 1);
    else if (e.key === 'ArrowDown') next = Math.min(last, active + 1);
    else return;
    e.preventDefault();
    clearTimeout(hoverTimer);
    cursor = null;
    jump(next, false);
    scrollTop = scroller.scrollTop;
    keyboardDate = groups[next].key;
  }
</script>

<div class="rail" bind:this={rail} style:height={`${railHeight}px`} data-sheet-timeline
  role="slider" tabindex="0" aria-label="Browse by date" aria-orientation="vertical"
  aria-valuemin="1" aria-valuemax={groups.length} aria-valuenow={index + 1} aria-valuetext={groups[index].label}
  onkeydown={keydown}
  onblur={() => keyboardDate = null}
  onpointerenter={point}
  onpointermove={point}
  onpointerdown={(e) => {
    if (e.button !== 0) return;
    point(e);
    dragging = e.pointerId;
    rail.setPointerCapture(e.pointerId);
    jump(index);
  }}
  onlostpointercapture={() => dragging = null}
  onpointerleave={() => {
    clearTimeout(hoverTimer);
    if (dragging === null) cursor = null;
  }}>
  {#each groups as group, i (group.key)}
    <span class="tick" class:month={group.key.slice(0, 7) !== groups[i-1]?.key.slice(0, 7)}
      class:current={index === i} style:--position={`${Math.round(group.top / extent * railHeight * ratio) / ratio}px`}></span>
  {/each}
  <span class="date" class:visible={cursor !== null} aria-hidden="true" data-grid-scroll-date-pill
    style:top={`${(cursor ?? tops[index] / extent) * 100}%`}>{groups[index].label}</span>
</div>

<style>
  .rail {
    position: absolute;
    top: calc(100% + 16px);
    right: 0;
    width: 20px;
    cursor: ns-resize;
    touch-action: none;
    user-select: none;
  }
  .rail::before {
    content: '';
    position: absolute;
    inset: 0 7px 0 auto;
    width: 1px;
    background: var(--border-subtle);
  }
  .rail:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px; }
  .tick {
    --thickness: 1px;
    position: absolute;
    top: clamp(0px, var(--position), 100% - var(--thickness));
    right: 7px;
    width: 5px;
    height: var(--thickness);
    background: var(--ink-muted);
    pointer-events: none;
  }
  .tick.month { width: 9px; }
  .tick.current { width: 11px; --thickness: 2px; background: var(--ink-primary); z-index: 1; }
  .date {
    position: absolute;
    right: 24px;
    transform: translateY(-50%);
    padding: 4px 10px;
    font-size: 12px;
    font-weight: 500;
    white-space: nowrap;
    border-radius: var(--radius-overlay);
    background: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    box-shadow: var(--shadow-toolbar);
    pointer-events: none;
    opacity: 0;
    transition: opacity 90ms;
  }
  .visible, .rail:focus-visible .date { opacity: 1; }
</style>
