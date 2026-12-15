<script lang="ts">
  import { dialArc } from '../lib/sampler/control';

  let { position, detent, centered, locked }: { position: number; detent: number; centered: boolean; locked: boolean } = $props();
  const arc = $derived(dialArc(position, centered));
</script>

<svg viewBox="-32 -32 64 64" aria-hidden="true" fill="none" stroke-linecap="round" class:locked>
  {#if centered}
    {#each [-135, -90, -45, 45, 90, 135] as angle}
      <path d="M0 -29 V-30.5" stroke="var(--ink-muted)" transform={'rotate(' + angle + ')'} />
    {/each}
  {/if}
  <circle class="track" r="25" pathLength="360" stroke-dasharray="270 360" transform="rotate(-225)" />
  {#if arc.sweep}
    <circle class="value" r="25" pathLength="360" stroke-dasharray={Math.abs(arc.sweep) + ' 360'}
      transform={'rotate(' + (Math.min(arc.start, arc.angle) - 90) + ')'} />
  {/if}
  <circle class="detent" cy="-30" r="1.4" transform={'rotate(' + dialArc(detent, false).angle + ')'} />
  <circle class="cap" r="19.5" />
  <path d="M0 -17 V-7" stroke="currentColor" stroke-width="2.5" transform={'rotate(' + arc.angle + ')'} />
</svg>

<style>
  svg { display: block; width: 100%; }
  .track { stroke: var(--sample-track); stroke-width: 1.6; }
  .value { stroke: var(--accent); stroke-width: 3; }
  .locked .value { stroke: var(--ink-secondary); }
  .detent { fill: var(--ink-secondary); }
  .cap { fill: var(--bg-subtle); stroke: var(--border-strong); vector-effect: non-scaling-stroke; }
  svg:not(.locked):hover .cap { fill: var(--bg-hover); }
  svg:not(.locked):active .cap { stroke: var(--accent); }
</style>
