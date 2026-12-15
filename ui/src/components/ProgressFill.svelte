<script lang="ts">
  let { percent, minimum = 0 }: { percent: number; minimum?: number } = $props();
  const scale = $derived(Math.max(minimum, Math.min(100, percent)) / 100);
  let previous = 0;
  let advancing = $state(false);

  $effect.pre(() => {
    advancing = scale > previous;
    previous = scale;
  });
</script>

<div class:advancing style:transform={'scaleX(' + scale + ')'}></div>

<style>
  div { height: 100%; background: var(--accent); transform-origin: left; }
  div:dir(rtl) { transform-origin: right; }
  @media (prefers-reduced-motion: no-preference) {
    .advancing { transition: transform 100ms linear; }
  }
</style>
