<script lang="ts">
  import { onDestroy } from 'svelte';
  import { copyTextWithFallback } from '../lib/assetActions';
  import { highlight, languageLabel } from '../lib/highlight';
  import Icon from './Icon.svelte';

  let { code, language, itemId, compact = false }: {
    code: string;
    language: string;
    itemId?: string;
    compact?: boolean;
  } = $props();

  const label = $derived(languageLabel(language));
  const tokens = $derived(highlight(code, language));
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
    timer = setTimeout(() => feedback = '', 1200);
  }
</script>

<div class="code-block" class:compact data-wzyrm-part="code-block">
  {#if !compact}
    <div class="code-bar" data-search-ignore>
      <span>{label}</span>
      <button type="button" aria-label="Copy code" onclick={copy}>
        <Icon name={feedback === 'Copied' ? 'check' : 'copy'} size={13} />
        <span aria-live="polite">{feedback || 'Copy'}</span>
      </button>
    </div>
  {/if}
  <pre><code>{#each tokens as token}{#if token.kind === 'plain'}{token.value}{:else}<span class={token.kind}>{token.value}</span>{/if}{/each}</code></pre>
</div>

<style>
  .code-block {
    max-width: 100%;
    min-width: 0;
    border-radius: var(--radius-card);
    background: var(--bg-subtle);
    color: var(--ink-primary);
    box-shadow: inset 0 0 0 1px var(--border-hairline);
  }
  .code-bar, button {
    display: flex;
    align-items: center;
    gap: 5px;
    font: 500 11.5px/1.3 var(--font-sans);
    color: var(--ink-secondary);
    user-select: none;
  }
  .code-bar {
    justify-content: space-between;
    padding: 4px 6px 4px 12px;
    border-bottom: 1px solid var(--border-subtle);
  }
  .code-bar > span {
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  button {
    cursor: pointer;
    border-radius: var(--radius-control);
    padding: 4px 6px;
    flex: none;
  }
  button:hover { color: var(--ink-primary); background: var(--bg-selected); }
  pre {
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
  code { font: inherit; }
  .compact { box-shadow: none; }
  .compact pre { overflow: hidden; padding: 3px 5px; font-size: 11.5px; }
  code :global(.keyword) { color: var(--syntax-keyword); font-weight: 600; }
  code :global(.name) { color: var(--syntax-name); }
  code :global(.string), code :global(.added) { color: var(--syntax-string); }
  code :global(.number), code :global(.removed) { color: var(--syntax-number); }
  code :global(.comment) { color: var(--syntax-comment); font-style: italic; }
  :global([data-theme="mono"]) code :global(.name) { font-weight: 500; }
  :global([data-theme="mono"]) code :global(.added) { text-decoration: underline; }
  :global([data-theme="mono"]) code :global(.removed) { text-decoration: line-through; }
</style>
