<script lang="ts">
  import { getSymbol, resolveCategorySymbolId, resolveChannelSymbolId } from '../lib/symbols';

  let {
    id,
    channel,
    category,
    fallback = 'channel',
    size = 16,
    class: className = ''
  }: {
    id?: string | null;
    channel?: { icon?: string | null; kind?: string; slug?: string } | null;
    category?: { icon?: string | null } | null;
    fallback?: 'channel' | 'category';
    size?: number;
    class?: string;
  } = $props();

  const symbol = $derived.by(() => {
    if (id !== undefined) return getSymbol(id, fallback);
    if (category !== undefined) return getSymbol(resolveCategorySymbolId(category), 'category');
    return getSymbol(resolveChannelSymbolId(channel), fallback);
  });
</script>

<svg
  data-symbol={symbol.id}
  width={size}
  height={size}
  viewBox="0 0 16 16"
  fill="none"
  stroke="currentColor"
  class={`shrink-0 ${className}`}
  aria-hidden="true"
>
  {#each symbol.shapes as shape}
    {#if shape.tag === 'path'}
      <path
        d={shape.d}
        stroke-width={shape.strokeWidth}
        stroke-linecap={shape.strokeLinecap}
        stroke-linejoin={shape.strokeLinejoin}
        fill={shape.fill}
        stroke={shape.stroke}
        opacity={shape.opacity}
      />
    {:else if shape.tag === 'rect'}
      <rect
        x={shape.x}
        y={shape.y}
        width={shape.width}
        height={shape.height}
        rx={shape.rx}
        stroke-width={shape.strokeWidth}
        fill={shape.fill}
        stroke={shape.stroke}
        opacity={shape.opacity}
      />
    {:else if shape.tag === 'circle'}
      <circle
        cx={shape.cx}
        cy={shape.cy}
        r={shape.r}
        stroke-width={shape.strokeWidth}
        fill={shape.fill}
        stroke={shape.stroke}
        opacity={shape.opacity}
      />
    {:else if shape.tag === 'ellipse'}
      <ellipse
        cx={shape.cx}
        cy={shape.cy}
        rx={shape.rx}
        ry={shape.ry}
        transform={shape.transform}
        stroke-width={shape.strokeWidth}
        fill={shape.fill}
        stroke={shape.stroke}
        opacity={shape.opacity}
      />
    {/if}
  {/each}
</svg>
