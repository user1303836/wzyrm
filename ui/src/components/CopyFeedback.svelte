<script lang="ts">
  import { onMount } from 'svelte';
  import { fade } from 'svelte/transition';
  import { MediaQuery } from 'svelte/reactivity';
  import { onCopyFeedback, type Point } from '../lib/copyFeedback';
  import Icon from './Icon.svelte';

  let point = $state.raw<Point>();
  const reduced = new MediaQuery('(prefers-reduced-motion: reduce)');
  onMount(() => {
    let timer: ReturnType<typeof setTimeout>;
    const unsubscribe = onCopyFeedback(next => {
      const scale = window.devicePixelRatio || 1;
      const snap = (v: number) => Math.round(v * scale) / scale;
      point = { x: snap(next.x), y: snap(next.y) };
      clearTimeout(timer);
      timer = setTimeout(() => point = undefined, 900);
    });
    return () => { clearTimeout(timer); unsubscribe(); };
  });

  function reveal(node: HTMLElement) {
    node.showPopover?.();
  }
</script>

{#if point}
  <span data-wzyrm-part="copy-feedback" role="status" popover="manual" use:reveal
    style:left={point.x + 'px'} style:top={point.y + 'px'} out:fade={{ duration: reduced.current ? 0 : 120 }}>
    <Icon name="check" size={14} strokeWidth={2} /><span class="sr-only">Copied</span>
  </span>
{/if}

<style>
  [popover] {
    position: fixed;
    inset: auto;
    margin: -12px;
    width: 24px;
    height: 24px;
    display: grid;
    place-items: center;
    pointer-events: none;
    z-index: 1000;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-card);
    color: var(--ink-primary);
    background: var(--bg-elevated);
    box-shadow: var(--shadow-toolbar);
  }
</style>
