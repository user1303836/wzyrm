<script lang="ts">
  import { SvelteSet } from 'svelte/reactivity';
  import { channelLabel } from '../lib/channels';
  import { parseMarkdown, type Block, type Inline } from '../lib/markdown';
  import CodeBlock from './CodeBlock.svelte';
  import Icon from './Icon.svelte';
  import TagLabel from './TagLabel.svelte';

  let { body, itemId, compact = false, article, onClickTag, onJumpChannel }: {
    body: string | Block[];
    itemId?: string;
    compact?: boolean;
    article?: 'inline' | 'reader' | 'preview';
    onClickTag?: (name: string) => void;
    onJumpChannel?: (slug: string) => void;
  } = $props();

  const blocks = $derived(typeof body === 'string' ? parseMarkdown(compact ? body.slice(0, 800) : body) : body);
  const revealed = new SvelteSet<Inline>();
</script>

{#snippet inline(nodes: Inline[], interactive: boolean)}
  {#each nodes as node}
    {#if node.kind === 'text'}
      {node.value}
    {:else if node.kind === 'code'}
      <code>{node.value}</code>
    {:else if node.kind === 'tag'}
      {#if interactive && onClickTag}
        <button type="button" class="mention" onclick={() => onClickTag?.(node.value)}><TagLabel name={node.value} /></button>
      {:else}
        <span class="mention"><TagLabel name={node.value} /></span>
      {/if}
    {:else if node.kind === 'channel'}
      {#if interactive && onJumpChannel}
        <button type="button" class="mention channel" title={channelLabel(node.value)}
          onclick={() => onJumpChannel?.(node.value)}>#{node.value}</button>
      {:else}
        #{node.value}
      {/if}
    {:else if node.kind === 'image'}
      <a class="figure" href={node.href} target="_blank" rel="noopener noreferrer">
        <Icon name="image" size={14} />{node.value || 'View image'}
      </a>
    {:else if node.kind === 'link' || node.kind === 'url'}
      {@const href = node.kind === 'link' ? node.href : node.value}
      {#if interactive}
        <a {href} title={node.kind === 'link' ? href : undefined} target="_blank" rel="noopener noreferrer" draggable="false">{#if node.kind === 'link'}{@render inline(node.children, false)}{:else}{node.value}{/if}</a>
      {:else if node.kind === 'link'}
        <span class="link">{@render inline(node.children, false)}</span>
      {:else}
        <span class="link">{node.value}</span>
      {/if}
    {:else if node.kind === 'spoiler'}
      {#if !interactive}
        <span class="spoiler"><span aria-hidden="true">{@render inline(node.children, false)}</span></span>
      {:else if revealed.has(node)}
        <span class="revealed">{@render inline(node.children, true)}</span>
      {:else}
        <button type="button" class="spoiler" aria-label="Reveal spoiler" onclick={() => revealed.add(node)}>
          <span aria-hidden="true">{@render inline(node.children, false)}</span>
        </button>
      {/if}
    {:else if node.kind === 'strong'}
      <strong>{@render inline(node.children, interactive)}</strong>
    {:else if node.kind === 'em'}
      <em>{@render inline(node.children, interactive)}</em>
    {:else if node.kind === 'strike'}
      <s>{@render inline(node.children, interactive)}</s>
    {:else if node.kind === 'underline'}
      <u>{@render inline(node.children, interactive)}</u>
    {/if}
  {/each}
{/snippet}

{#snippet content(parts: Block[])}
  {#each parts as block}
    {#if block.kind === 'fence'}
      {#key block.value}
        <CodeBlock code={block.value} language={block.language} {itemId} compact={compact || article === 'preview'} />
      {/key}
    {:else if block.kind === 'heading'}
      <svelte:element this={'h' + block.level} class="heading">{@render inline(block.children, !compact)}</svelte:element>
    {:else if block.kind === 'quote'}
      <blockquote>{@render content(block.blocks)}</blockquote>
    {:else if block.kind === 'list'}
      <svelte:element this={block.start == null ? 'ul' : 'ol'} start={block.start}>
        {#each block.items as row}
          <li class:task={row.checked != null}>
            {#if row.checked != null}
              <span class="box" class:checked={row.checked} role="img" aria-label={row.checked ? 'Completed' : 'To do'}>
                {#if row.checked}<Icon name="check" size={11} strokeWidth={2} />{/if}
              </span>
            {/if}
            {@render inline(row.children, !compact)}
            {#if row.blocks}{@render content(row.blocks)}{/if}
          </li>
        {/each}
      </svelte:element>
    {:else if block.kind === 'rule'}
      <hr />
    {:else}
      <p class:subtext={block.kind === 'subtext'}>{@render inline(block.children, !compact)}</p>
    {/if}
  {/each}
{/snippet}

<div data-message-body={!article || undefined} data-article-body={article} class="message-body" class:compact>{@render content(blocks)}</div>

<style>
  .message-body {
    min-width: 0;
    max-width: 100%;
    color: var(--ink-primary);
    font-size: 13.5px;
    line-height: 1.55;
    overflow-wrap: anywhere;
    user-select: text;
  }
  .message-body > :global(* + *), blockquote > :global(* + *) { margin-top: 6px; }
  p, li, .heading { white-space: pre-wrap; }
  strong { font-weight: 600; }
  u { text-underline-offset: 2px; }
  a, .link, .channel { color: var(--accent); }
  a:hover { color: var(--accent-hover); text-decoration: underline; text-underline-offset: 2px; }
  code { font: 400 .91em/1.4 var(--font-mono); }
  .mention {
    font: 400 min(12px, .94em)/1.4 var(--font-mono);
    letter-spacing: normal;
    max-width: 100%;
    color: var(--ink-secondary);
    background: var(--bg-subtle);
    padding: 0 4px;
    border-radius: 4px;
    white-space: normal;
    vertical-align: baseline;
  }
  .heading .mention { vertical-align: 2px; }
  button { cursor: pointer; }
  button.mention:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .mention.channel { background: var(--accent-soft); color: var(--accent); }
  .spoiler, .revealed {
    display: inline;
    padding: 0 4px;
    border-radius: 4px;
    background: var(--bg-subtle);
    box-decoration-break: clone;
    -webkit-box-decoration-break: clone;
  }
  .spoiler { max-width: 100%; background: var(--ink-secondary); user-select: none; }
  .spoiler > span { visibility: hidden; }
  button.spoiler:hover { background: var(--ink-muted); }
  .heading { font-weight: 600; line-height: 1.35; letter-spacing: -.015em; }
  h1.heading { font-size: 1.38em; }
  h2.heading { font-size: 1.2em; }
  h3.heading { font-size: 1.06em; }
  .subtext { font-size: .9em; color: var(--ink-secondary); }
  blockquote {
    padding-left: 11px;
    border-left: 3px solid var(--border-strong);
    color: var(--ink-secondary);
  }
  hr { border: 0; border-top: 1px solid var(--border-subtle); }
  ul, ol { padding-left: 1.55em; }
  ul { list-style-type: disc; }
  ol { list-style-type: decimal; }
  li::marker { color: var(--ink-secondary); font-variant-numeric: tabular-nums; }
  .task { list-style: none; position: relative; }
  .box {
    display: grid;
    place-items: center;
    position: absolute;
    left: -1.45em;
    top: .3em;
    width: 1em;
    height: 1em;
    border-radius: 3px;
    border: 1px solid var(--ink-muted);
  }
  .box.checked { background: var(--ink-secondary); border-color: var(--ink-secondary); color: var(--bg-canvas); }
  .compact { overflow: hidden; font-size: inherit; line-height: inherit; user-select: inherit; }
  .compact .heading { font-size: 1.1em; }
  .compact > :global(* + *) { margin-top: 3px; }

  [data-article-body] { font-size: 14.5px; line-height: 1.65; }
  [data-article-body="reader"] { font-size: 16px; line-height: 1.7; }
  [data-article-body="preview"] { font-size: 13px; line-height: 1.55; }
  [data-article-body] > :global(* + *), [data-article-body] blockquote > :global(* + *) { margin-top: 1em; }
  [data-article-body] > .heading:not(:first-child) { margin-top: 1.6em; }
  [data-article-body] .heading { text-wrap: balance; }
  [data-article-body] .heading + :global(*) { margin-top: .5em; }
  [data-article-body] h1 { font-size: 1.36em; }
  [data-article-body] h2 { font-size: 1.22em; }
  [data-article-body] h3 { font-size: 1.1em; }
  [data-article-body] :is(h4, h5, h6) { font-size: 1em; }
  [data-article-body] li + li, [data-article-body] li > :is(ul, ol) { margin-top: .35em; }
  [data-article-body] blockquote { padding-left: 1em; }
  [data-article-body] a { text-underline-offset: .18em; text-decoration: underline; }
  .figure {
    display: inline-flex;
    max-width: 100%;
    gap: 6px;
    align-items: baseline;
    font-size: .9em;
  }
  .figure :global(svg) { flex: none; align-self: center; }
  [data-article-body] p:has(> .figure:only-child) + p:has(> em:only-child) {
    margin-top: .3em;
    color: var(--ink-secondary);
    font-size: .92em;
  }
</style>
