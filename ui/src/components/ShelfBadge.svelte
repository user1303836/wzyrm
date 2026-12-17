<script lang="ts">
  import Icon from './Icon.svelte';
  let { stream = false, video = false, stacked = false, visual = false }:
    { stream?: boolean; video?: boolean; stacked?: boolean; visual?: boolean } = $props();
</script>

<span class:stream class:video class:stacked class:visual
  role="img" aria-label="On shelf" title="On shelf">
  <Icon name="layers" size={14} />
</span>

<style>
  span {
    position: absolute;
    z-index: 2;
    contain: strict;
    background: var(--bg-elevated);
    color: var(--ink-secondary);
    top: 7px;
    right: 7px;
    width: 20px;
    height: 20px;
    border-radius: var(--radius-control);
    pointer-events: none;
    display: grid;
    place-items: center;
  }
  .visual { color: var(--media-control-border); background: color-mix(in srgb, var(--bg-media) 80%, transparent); }
  .video { top: 32px; }
  .stacked { margin-top: 9px; }
  .stream { top: 5px; right: 12px; }
  :global(article:is(:hover, :focus-within)) .stream { visibility: hidden; }
</style>
