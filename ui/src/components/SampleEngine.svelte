<script lang="ts">
  import type { VoiceSettings } from '../lib/sampler/types';

  let { settings: p }: { settings: VoiceSettings } = $props();
  const windows = [-4, -3, -2, -1, 1, 2, 3, 4, 0];
  const offsets = [-2, 4, -1, 2, 1, -3, 3, -2, 0];
  const grain = $derived(10 + 34 * Math.sqrt((p.grainSizeMs - 5) / 255));
  const cycle = $derived(20 + 48 * (p.cycleMs - 5) / 95);
  const overlap = $derived(cycle * p.crossfadeRatio);
</script>

<svg viewBox="0 0 96 40" fill="none" aria-hidden="true" stroke-linecap="round" stroke-linejoin="round"
  class:enabled={p.stretch}>
  {#if p.algorithm === 'grain-texture'}
    {#each windows as i, j}
      {@const scatter = offsets[j] * p.flux}
      {@const x = 48 + i * (5 + grain / 5) + scatter}
      {@const h = i === 0 ? 24 : 21 + scatter * 2.5}
      <g class:primary={i === 0} transform={'translate(' + x + ' 32)'}>
        <path d={`M${-grain / 2} 0 C${-grain / 4} 0 ${-grain / 4} ${-h} 0 ${-h} S${grain / 4} 0 ${grain / 2} 0`} />
        <path d="M0 3 v2" />
      </g>
    {/each}
  {:else}
    {#each windows as i}
      {@const x = 48 - cycle / 2 + i * (cycle - overlap)}
      <g class:primary={i === 0} transform={'translate(' + x + ' 32)'}>
        <path d={`M0 0 L${overlap} -24 H${cycle - overlap} L${cycle} 0`} />
        <path d="M0 3 v2" />
      </g>
    {/each}
  {/if}
</svg>

<style>
  svg { display: block; width: 100%; stroke: var(--sample-track); stroke-width: 1.25; overflow: hidden; }
  .primary { stroke-width: 2; stroke: var(--ink-primary); }
  .enabled .primary { stroke: var(--accent); fill: var(--accent-soft); }
</style>
