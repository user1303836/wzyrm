<script module lang="ts">
  const pending = new Map<Element, () => void>();
  let observer: IntersectionObserver | undefined;

  // A range selection can cover thousands of Grid cells beyond the viewport.
  function watch(node: HTMLElement, reveal: () => void) {
    observer ??= new IntersectionObserver(changes => {
      for (const entry of changes) if (entry.isIntersecting) pending.get(entry.target)?.();
    }, { rootMargin: '100px' });
    function stop() {
      observer?.unobserve(node);
      pending.delete(node);
      if (!pending.size) {
        observer?.disconnect();
        observer = undefined;
      }
    }
    pending.set(node, () => { stop(); reveal(); });
    observer.observe(node);
    return { destroy: stop };
  }
</script>

<script lang="ts">
  import Icon from './Icon.svelte';
  let { stream = false, video = false, stacked = false, visual = false }:
    { stream?: boolean; video?: boolean; stacked?: boolean; visual?: boolean } = $props();
  let visible = $state(false);
</script>

<span use:watch={() => visible = true} class:stream class:video class:stacked class:visual
  role="img" aria-label="On shelf" title="On shelf">
  {#if visible}<Icon name="layers" size={14} />{/if}
</span>

<style>
  span {
    position: absolute;
    top: 7px;
    right: 7px;
    width: 20px;
    height: 20px;
    border-radius: var(--radius-control);
    pointer-events: none;
    display: grid;
    place-items: center;
  }
  span:has(> :global(svg)) { background: var(--bg-elevated); color: var(--ink-secondary); }
  .visual:has(> :global(svg)) { color: var(--media-control-border); background: color-mix(in srgb, var(--bg-media) 80%, transparent); }
  .video { top: 32px; }
  .stacked { margin-top: 9px; }
  .stream { top: 5px; right: 12px; }
  :global(article:is(:hover, :focus-within)) .stream { visibility: hidden; }
</style>
