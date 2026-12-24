<script module lang="ts">
  let nextMarkerId = 0;
</script>

<script lang="ts">
  import { onDestroy } from 'svelte';
  import { copyTextWithFallback } from '../lib/assetActions';
  import { parseMermaid } from '../lib/mermaid';
  import CodeBlock from './CodeBlock.svelte';
  import Icon from './Icon.svelte';

  let {
    code,
    itemId,
    compact = false,
    preferSource = false
  }: {
    code: string;
    itemId?: string;
    compact?: boolean;
    preferSource?: boolean;
  } = $props();

  const diagram = $derived(!compact ? parseMermaid(code) : null);
  let manualView = $state<'diagram' | 'source' | null>(null);
  const showingSource = $derived(manualView ? manualView === 'source' : preferSource);
  const markerId = `wzyrm-mmd-arrow-${++nextMarkerId}`;

  let feedback = $state('');
  let timer: ReturnType<typeof setTimeout>;
  onDestroy(() => clearTimeout(timer));

  async function copy(event: MouseEvent) {
    event.stopPropagation();
    const button = event.currentTarget as HTMLButtonElement;
    const ok = await copyTextWithFallback(code, itemId);
    if (!button.isConnected) return;
    feedback = ok ? 'Copied' : 'Copy failed';
    clearTimeout(timer);
    timer = setTimeout(() => { feedback = ''; }, 1200);
  }
</script>

{#if !diagram}
  <CodeBlock {code} language="mermaid" {itemId} {compact} />
{:else}
  <div class="mermaid-block" data-article-mermaid>
    <div class="mermaid-bar" data-search-ignore>
      <span class="mermaid-title">Mermaid</span>
      <div class="mermaid-controls">
        <div class="mermaid-toggle" role="group" aria-label="Mermaid view">
          <button
            type="button"
            aria-pressed={!showingSource}
            onclick={() => { manualView = 'diagram'; }}
          >
            Diagram
          </button>
          <button
            type="button"
            aria-pressed={showingSource}
            onclick={() => { manualView = 'source'; }}
          >
            Source
          </button>
        </div>
        <button type="button" class="copy-btn" aria-label="Copy Mermaid source" onclick={copy}>
          <Icon name={feedback === 'Copied' ? 'check' : 'copy'} size={13} />
          <span aria-live="polite">{feedback || 'Copy'}</span>
        </button>
      </div>
    </div>

    {#if showingSource}
      <pre class="mermaid-source"><code>{code}</code></pre>
    {:else}
      <div class="mermaid-stage" data-search-ignore>
        <svg
          class="mermaid-svg"
          viewBox={`0 0 ${diagram.width} ${diagram.height}`}
          width={diagram.width}
          height={diagram.height}
          role="img"
          aria-label={diagram.kind === 'sequence' ? 'Sequence diagram' : 'Flowchart diagram'}
        >
          <defs>
            <marker
              id={markerId}
              viewBox="0 0 10 10"
              refX="8.5"
              refY="5"
              markerWidth="7"
              markerHeight="7"
              orient="auto-start-reverse"
            >
              <path d="M 1 1.5 L 9 5 L 1 8.5 z" class="mmd-arrow-head" />
            </marker>
          </defs>

          {#if diagram.lifelines}
            {#each diagram.lifelines as line}
              <line x1={line.x} y1={line.y1} x2={line.x} y2={line.y2} class="mmd-lifeline" />
            {/each}
          {/if}

          {#each diagram.edges as edge}
            <path
              d={edge.path}
              class="mmd-edge"
              class:dotted={edge.style === 'dotted'}
              class:thick={edge.style === 'thick'}
              marker-end={edge.arrow ? `url(#${markerId})` : undefined}
            />
            {#if edge.label && edge.labelPos}
              <text x={edge.labelPos.x} y={edge.labelPos.y} text-anchor="middle" class="mmd-edge-label">
                {edge.label}
              </text>
            {/if}
          {/each}

          {#each diagram.nodes as node}
            <g class="mmd-node">
              {#if node.shape === 'diamond'}
                <polygon
                  points={`${node.x + node.w / 2},${node.y} ${node.x + node.w},${node.y + node.h / 2} ${node.x + node.w / 2},${node.y + node.h} ${node.x},${node.y + node.h / 2}`}
                  class="mmd-shape"
                />
              {:else if node.shape === 'circle'}
                <circle
                  cx={node.x + node.w / 2}
                  cy={node.y + node.h / 2}
                  r={Math.min(node.w, node.h) / 2}
                  class="mmd-shape"
                />
              {:else}
                <rect
                  x={node.x}
                  y={node.y}
                  width={node.w}
                  height={node.h}
                  rx={node.shape === 'stadium' ? node.h / 2 : node.shape === 'round' ? 10 : 6}
                  class="mmd-shape"
                  class:actor={node.shape === 'actor'}
                />
              {/if}
              <text
                x={node.x + node.w / 2}
                y={node.y + node.h / 2}
                text-anchor="middle"
                dominant-baseline="central"
                class="mmd-node-label"
              >
                {node.label}
              </text>
            </g>
          {/each}
        </svg>
      </div>
    {/if}
  </div>
{/if}

<style>
  .mermaid-block {
    max-width: 100%;
    min-width: 0;
    border-radius: var(--radius-card);
    background: var(--bg-subtle);
    color: var(--ink-primary);
    box-shadow: inset 0 0 0 1px var(--border-hairline);
    overflow: hidden;
  }
  .mermaid-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 4px 6px 4px 12px;
    border-bottom: 1px solid var(--border-subtle);
    font: 500 11.5px/1.3 var(--font-sans);
    color: var(--ink-secondary);
    user-select: none;
  }
  .mermaid-title {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .mermaid-controls {
    display: flex;
    align-items: center;
    gap: 6px;
    flex: none;
  }
  .mermaid-toggle {
    display: inline-flex;
    padding: 1px;
    border-radius: var(--radius-control);
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
  }
  .mermaid-toggle button {
    padding: 2px 7px;
    border-radius: calc(var(--radius-control) - 2px);
    font: 500 11px/1.35 var(--font-sans);
    color: var(--ink-secondary);
    cursor: pointer;
    transition: background-color 110ms ease, color 110ms ease;
  }
  .mermaid-toggle button[aria-pressed='true'] {
    background: var(--bg-selected);
    color: var(--ink-primary);
  }
  .copy-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 4px 6px;
    border-radius: var(--radius-control);
    font: 500 11.5px/1.3 var(--font-sans);
    color: var(--ink-secondary);
    cursor: pointer;
    transition: background-color 110ms ease, color 110ms ease;
  }
  .copy-btn:hover {
    background: var(--bg-selected);
    color: var(--ink-primary);
  }
  .mermaid-stage {
    padding: 14px;
    background: var(--bg-canvas);
    overflow-x: auto;
    overscroll-behavior-x: contain;
  }
  .mermaid-svg {
    display: block;
    margin-inline: auto;
    max-width: 100%;
    height: auto;
  }
  .mmd-shape {
    fill: var(--bg-subtle);
    stroke: var(--border-strong);
    stroke-width: 1.25;
  }
  .mmd-shape.actor {
    fill: var(--bg-elevated);
  }
  .mmd-node-label {
    fill: var(--ink-primary);
    font: 500 12px/1.2 var(--font-sans);
  }
  .mmd-lifeline {
    stroke: var(--border-subtle);
    stroke-width: 1.25;
    stroke-dasharray: 4 4;
  }
  .mmd-edge {
    fill: none;
    stroke: var(--ink-muted);
    stroke-width: 1.4;
  }
  .mmd-edge.dotted {
    stroke-dasharray: 4 3;
  }
  .mmd-edge.thick {
    stroke: var(--accent);
    stroke-width: 2;
  }
  .mmd-arrow-head {
    fill: var(--ink-muted);
  }
  .mmd-edge-label {
    fill: var(--ink-secondary);
    font: 400 11px/1.2 var(--font-mono);
    paint-order: stroke;
    stroke: var(--bg-canvas);
    stroke-width: 4px;
    stroke-linejoin: round;
  }
  .mermaid-source {
    margin: 0;
    max-width: 100%;
    padding: 10px 12px;
    overflow-x: auto;
    overscroll-behavior-x: contain;
    white-space: pre;
    overflow-wrap: normal;
    tab-size: 4;
    font: 400 12.5px/1.55 var(--font-mono);
    font-variant-ligatures: none;
  }
  .mermaid-source code {
    font: inherit;
  }
</style>
