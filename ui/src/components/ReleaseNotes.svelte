<script lang="ts">
  import type { Block, Inline } from '../lib/markdown';
  import { isTauri, openExternalUrl } from '../lib/native';
  import {
    formatReleaseDate,
    formatReleaseDateExact,
    isSafeReleaseUrl,
    parseReleaseNotes
  } from '../lib/releaseNotes';
  import Icon from './Icon.svelte';

  let {
    notes,
    version,
    pubDate = null,
    releaseUrl = null,
    showReleaseLink = true,
    expanded = $bindable(false)
  }: {
    notes: string | null | undefined;
    version: string;
    pubDate?: string | null;
    releaseUrl?: string | null;
    showReleaseLink?: boolean;
    expanded?: boolean;
  } = $props();

  const parsed = $derived(parseReleaseNotes(notes, version));
  const dateLabel = $derived(formatReleaseDate(pubDate));
  const exactDate = $derived(formatReleaseDateExact(pubDate));
  const safeReleaseUrl = $derived(showReleaseLink && isSafeReleaseUrl(releaseUrl) ? releaseUrl! : null);

  let scrollEl = $state<HTMLDivElement>();
  let hasOverflow = $state(false);
  let canScrollUp = $state(false);
  let canScrollDown = $state(false);

  function measureOverflow() {
    const el = scrollEl;
    if (!el || expanded) {
      canScrollUp = false;
      canScrollDown = false;
      return;
    }
    const overflow = el.scrollHeight > el.clientHeight + 2;
    hasOverflow = overflow;
    canScrollUp = overflow && el.scrollTop > 2;
    canScrollDown = overflow && el.scrollTop + el.clientHeight < el.scrollHeight - 2;
  }

  function handleExternalLink(event: MouseEvent, href: string) {
    if (!isSafeReleaseUrl(href)) {
      event.preventDefault();
      return;
    }
    if (isTauri() && event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
      event.preventDefault();
      openExternalUrl(href).catch(() => {});
    }
  }

  $effect(() => {
    void notes;
    void version;
    expanded = false;
  });

  $effect(() => {
    const el = scrollEl;
    if (!el) return;
    void expanded;
    void parsed;
    const ro = new ResizeObserver(measureOverflow);
    ro.observe(el);
    const content = el.firstElementChild;
    if (content) ro.observe(content);
    el.addEventListener('scroll', measureOverflow, { passive: true });
    measureOverflow();
    return () => {
      ro.disconnect();
      el.removeEventListener('scroll', measureOverflow);
    };
  });
</script>

{#snippet renderInline(nodes: Inline[])}{#each nodes as node}{#if node.kind === 'text'}{node.value}{:else if node.kind === 'break'}<br />{:else if node.kind === 'footnoteRef'}<sup>{node.label}</sup>{:else if node.kind === 'omission'}{:else if node.kind === 'code' || node.kind === 'math'}<code class="rn-code">{node.value}</code>{:else if node.kind === 'strong'}<strong>{@render renderInline(node.children)}</strong>{:else if node.kind === 'em'}<em>{@render renderInline(node.children)}</em>{:else if node.kind === 'strike'}<s>{@render renderInline(node.children)}</s>{:else if node.kind === 'underline'}<u>{@render renderInline(node.children)}</u>{:else if node.kind === 'link' || node.kind === 'url'}{@const href = node.kind === 'link' ? node.href : node.value}{#if isSafeReleaseUrl(href)}<a class="rn-link" {href} title={node.kind === 'link' ? href : undefined} target="_blank" rel="noopener noreferrer" onclick={(e) => handleExternalLink(e, href)}>{#if node.kind === 'link'}{@render renderInline(node.children)}{:else}{node.value}{/if}</a>{:else if node.kind === 'link'}{@render renderInline(node.children)}{:else}{node.value}{/if}{:else if node.kind === 'image'}{#if isSafeReleaseUrl(node.href)}<a class="rn-link rn-figure" href={node.href} target="_blank" rel="noopener noreferrer" onclick={(e) => handleExternalLink(e, node.href)}><Icon name="image" size={12} /><span>{node.value || 'View image'}</span></a>{:else if node.value}{node.value}{/if}{:else if 'children' in node}{@render renderInline(node.children)}{:else}{node.value}{/if}{/each}{/snippet}

{#snippet renderBlocks(blocks: Block[], depth: number)}
  {#each blocks as block, i}
    {#if block.kind === 'heading'}
      <svelte:element
        this={block.level <= 3 ? 'h5' : 'h6'}
        class="rn-heading"
        class:rn-heading-major={block.level <= 2}
        class:rn-section-gap={depth === 0 && i > 0 && blocks[i - 1]?.kind !== 'rule'}
      >{@render renderInline(block.children)}</svelte:element>
    {:else if block.kind === 'list'}
      {#if block.start == null}
        <ul class="rn-list" class:rn-list-nested={depth > 0}>
          {#each block.items as row}
            <li class:rn-bullet={row.checked == null} class:rn-task={row.checked != null}>
              {#if row.checked != null}
                <span
                  class="rn-checkbox"
                  class:checked={row.checked}
                  role="img"
                  aria-label={row.checked ? 'Completed' : 'To do'}
                >
                  {#if row.checked}<Icon name="check" size={10} strokeWidth={2.2} />{/if}
                </span>
              {/if}
              <div class="rn-item-body">
                <div class="rn-inline">{@render renderInline(row.children)}</div>
                {#if row.blocks?.length}
                  <div class="rn-nested">{@render renderBlocks(row.blocks, depth + 1)}</div>
                {/if}
              </div>
            </li>
          {/each}
        </ul>
      {:else}
        <ol class="rn-ol" start={block.start}>
          {#each block.items as row}
            <li>
              <div class="rn-item-body">
                <div class="rn-inline">{@render renderInline(row.children)}</div>
                {#if row.blocks?.length}
                  <div class="rn-nested">{@render renderBlocks(row.blocks, depth + 1)}</div>
                {/if}
              </div>
            </li>
          {/each}
        </ol>
      {/if}
    {:else if block.kind === 'fence' || block.kind === 'math'}
      <pre class="rn-pre"><code>{block.value}</code></pre>
    {:else if block.kind === 'quote' || block.kind === 'callout'}
      <blockquote class="rn-quote">{@render renderBlocks(block.blocks, depth + 1)}</blockquote>
    {:else if block.kind === 'details'}
      <details><summary>{@render renderInline(block.summary)}</summary>{@render renderBlocks(block.blocks, depth + 1)}</details>
    {:else if block.kind === 'table'}
      <table>
        <thead><tr>{#each block.header as cell}<th>{@render renderInline(cell)}</th>{/each}</tr></thead>
        <tbody>{#each block.rows as row}<tr>{#each row as cell}<td>{@render renderInline(cell)}</td>{/each}</tr>{/each}</tbody>
      </table>
    {:else if block.kind === 'deflist'}
      <dl>{#each block.items as item}<dt>{@render renderInline(item.term)}</dt>{#each item.definitions as defs}<dd>{@render renderBlocks(defs, depth + 1)}</dd>{/each}{/each}</dl>
    {:else if block.kind === 'footnotes'}
      <ol class="rn-ol">{#each block.items as fn}<li>{@render renderBlocks(fn.blocks, depth + 1)}</li>{/each}</ol>
    {:else if block.kind === 'rule' || block.kind === 'omission'}
      <hr class="rn-rule" />
    {:else}
      <p
        class="rn-paragraph"
        class:rn-lead={depth === 0 && i === 0 && parsed.hasLeadParagraph}
        class:rn-subtext={block.kind === 'subtext'}
      >{@render renderInline(block.children)}</p>
    {/if}
  {/each}
{/snippet}

<div class="rn-shell" data-wzyrm-part="release-notes">
  <header class="rn-header" class:sticky-expanded={expanded}>
    <div role="status" class="rn-header-copy">
      <h4 class="rn-title">
        <span>What’s new in</span>
        <span class="rn-version font-mono-meta">v{version}</span>
      </h4>
      <div class="rn-meta">
        {#if dateLabel}
          <span>Released <time datetime={pubDate ?? undefined} title={exactDate || undefined}>{dateLabel}</time></span>
        {:else}
          <span>Update available</span>
        {/if}
      </div>
    </div>

    {#if hasOverflow || expanded || safeReleaseUrl}
      <div class="rn-header-actions">
        {#if hasOverflow || expanded}
          <button
            type="button"
            class="rn-toggle"
            aria-expanded={expanded}
            onclick={() => { expanded = !expanded; }}
          >
            <Icon name={expanded ? 'chevron-up' : 'chevron-down'} size={12} />
            <span>{expanded ? 'Collapse' : 'Expand'}</span>
          </button>
        {/if}
        {#if safeReleaseUrl}
          <a
            class="rn-ext-link"
            href={safeReleaseUrl}
            target="_blank"
            rel="noopener noreferrer"
            onclick={(e) => handleExternalLink(e, safeReleaseUrl)}
          >
            <span>Full notes</span>
            <Icon name="external-link" size={11} />
          </a>
        {/if}
      </div>
    {/if}
  </header>

  <div class="rn-body-wrap">
    {#if !expanded && canScrollUp}
      <div class="rn-fade rn-fade-top" aria-hidden="true"></div>
    {/if}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <div
      bind:this={scrollEl}
      class="rn-scroll"
      class:expanded
      role="region"
      aria-label="Release notes"
      tabindex={hasOverflow && !expanded ? 0 : undefined}
    >
      <div class="rn-content">
        {#if parsed.isEmpty}
          <p class="rn-empty">No release notes were included for this version.</p>
        {:else}
          {@render renderBlocks(parsed.blocks, 0)}
        {/if}
      </div>
    </div>
    {#if !expanded && canScrollDown}
      <div class="rn-fade rn-fade-bottom" aria-hidden="true"></div>
    {/if}
  </div>
</div>

<style>
  .rn-shell {
    min-width: 0;
  }

  .rn-header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
    padding: 11px 14px;
    background: var(--bg-subtle);
    border-bottom: 1px solid var(--border-hairline);
  }

  .rn-header.sticky-expanded {
    position: sticky;
    top: -16px;
    z-index: 2;
  }

  .rn-header-copy {
    min-width: 0;
  }

  .rn-title {
    margin: 0;
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
    font-size: 13.5px;
    font-weight: 600;
    line-height: 1.3;
    letter-spacing: -0.015em;
    color: var(--ink-primary);
  }

  .rn-version {
    font-size: 11.5px;
    font-weight: 500;
    line-height: 1.35;
    letter-spacing: 0;
    color: var(--ink-primary);
    background: var(--bg-canvas);
    border: 1px solid var(--border-subtle);
    padding: 1px 6px;
    border-radius: 4px;
  }

  .rn-meta {
    margin-top: 2px;
    font-size: 11.5px;
    line-height: 1.35;
    color: var(--ink-secondary);
  }

  .rn-header-actions {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-shrink: 0;
  }

  .rn-toggle,
  .rn-ext-link {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 3px 7px;
    min-height: 24px;
    border-radius: var(--radius-control);
    font-size: 11.5px;
    font-weight: 500;
    line-height: 1.2;
    color: var(--ink-secondary);
    cursor: pointer;
    transition: background-color 110ms ease, color 110ms ease;
  }

  .rn-toggle:hover,
  .rn-ext-link:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .rn-ext-link:hover {
    color: var(--accent);
    text-decoration: none;
  }

  .rn-body-wrap {
    position: relative;
    background: var(--bg-canvas);
  }

  .rn-scroll {
    padding: 14px 16px 16px;
    max-height: clamp(148px, 46vh - 80px, 360px);
    overflow-y: auto;
    user-select: text;
    scrollbar-width: thin;
    scrollbar-color: var(--scrollbar-thumb) transparent;
  }

  .rn-scroll:focus-visible {
    --focus-offset: -3px;
  }

  @media (max-width: 480px) {
    .rn-header {
      padding: 10px 12px;
      gap: 6px;
    }
    .rn-scroll {
      padding: 12px 13px 14px;
    }
  }

  @media (max-height: 600px) {
    .rn-scroll {
      max-height: clamp(104px, 34vh - 50px, 148px);
    }
  }

  .rn-scroll.expanded {
    max-height: none;
    overflow-y: visible;
  }

  .rn-fade {
    position: absolute;
    left: 0;
    right: 10px;
    pointer-events: none;
    z-index: 1;
  }

  .rn-fade-top {
    top: 0;
    height: 18px;
    background: linear-gradient(
      to bottom,
      var(--bg-canvas),
      color-mix(in srgb, var(--bg-canvas) 0%, transparent)
    );
  }

  .rn-fade-bottom {
    bottom: 0;
    height: 28px;
    background: linear-gradient(
      to top,
      var(--bg-canvas),
      color-mix(in srgb, var(--bg-canvas) 0%, transparent)
    );
  }

  .rn-content {
    min-width: 0;
    overflow-wrap: break-word;
  }

  .rn-empty {
    margin: 0;
    font-size: 12.5px;
    line-height: 1.5;
    color: var(--ink-secondary);
  }

  .rn-paragraph {
    margin: 0;
    font-size: 13px;
    line-height: 1.55;
    color: var(--ink-primary);
    white-space: pre-wrap;
  }

  .rn-lead {
    font-size: 13px;
    line-height: 1.55;
    color: var(--ink-primary);
  }

  .rn-subtext {
    font-size: 11.5px;
    color: var(--ink-secondary);
  }

  .rn-heading {
    margin: 0 0 8px;
    font-size: 12px;
    font-weight: 600;
    line-height: 1.3;
    letter-spacing: -0.005em;
    color: var(--ink-secondary);
  }

  .rn-heading-major {
    font-size: 13px;
    letter-spacing: -0.015em;
    color: var(--ink-primary);
  }

  .rn-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
    white-space: normal;
  }

  .rn-list-nested {
    gap: 5px;
  }

  .rn-bullet,
  .rn-task {
    position: relative;
    padding-left: 15px;
  }

  .rn-bullet::before {
    content: '';
    position: absolute;
    left: 2px;
    top: 0.62em;
    width: 4px;
    height: 4px;
    border-radius: 999px;
    background: var(--ink-muted);
  }

  .rn-list-nested > .rn-bullet::before {
    width: 4.5px;
    height: 4.5px;
    background: transparent;
    border: 1px solid var(--ink-muted);
  }

  .rn-task {
    padding-left: 19px;
  }

  .rn-checkbox {
    position: absolute;
    left: 0;
    top: 0.28em;
    width: 13px;
    height: 13px;
    border-radius: 3px;
    border: 1px solid var(--border-strong);
    display: grid;
    place-items: center;
  }

  .rn-checkbox.checked {
    background: var(--ink-secondary);
    border-color: var(--ink-secondary);
    color: var(--bg-canvas);
  }

  .rn-ol {
    margin: 0;
    padding-left: 1.45em;
    list-style-type: decimal;
    display: flex;
    flex-direction: column;
    gap: 8px;
    white-space: normal;
  }

  .rn-ol > li::marker {
    color: var(--ink-muted);
    font-size: 11.5px;
    font-variant-numeric: tabular-nums;
  }

  .rn-item-body {
    font-size: 12.5px;
    line-height: 1.58;
    color: color-mix(in srgb, var(--ink-primary) 86%, var(--ink-secondary));
    white-space: normal;
  }

  .rn-inline {
    white-space: pre-wrap;
  }

  .rn-nested {
    margin-top: 6px;
    white-space: normal;
  }

  .rn-content :global(strong) {
    font-weight: 600;
    color: var(--ink-primary);
  }

  .rn-content :global(em) {
    font-style: italic;
  }

  .rn-content :global(s) {
    color: var(--ink-muted);
  }

  .rn-code {
    font-family: var(--font-mono);
    font-size: 0.87em;
    font-weight: 400;
    color: var(--ink-primary);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    border-radius: 4px;
    padding: 0.5px 3px;
    overflow-wrap: break-word;
    box-decoration-break: clone;
    -webkit-box-decoration-break: clone;
  }

  .rn-link {
    color: var(--accent);
    text-decoration: none;
    text-underline-offset: 2px;
  }

  .rn-link:hover {
    color: var(--accent-hover);
    text-decoration: underline;
  }

  .rn-figure {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .rn-pre {
    margin: 0;
    padding: 9px 11px;
    border-radius: var(--radius-control);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    overflow-x: auto;
    font-family: var(--font-mono);
    font-size: 11.5px;
    line-height: 1.5;
    color: var(--ink-primary);
    white-space: pre;
  }

  .rn-pre code {
    font: inherit;
    background: none;
    border: 0;
    padding: 0;
  }

  .rn-quote {
    margin: 0;
    padding-left: 11px;
    border-left: 2px solid var(--border-strong);
    color: var(--ink-secondary);
  }

  .rn-quote :global(.rn-paragraph) {
    color: var(--ink-secondary);
    font-size: 12.5px;
  }

  /* Keep sibling spacing after block margin resets so equal-specificity resets cannot cancel it. */
  .rn-content > :global(* + *),
  .rn-quote > :global(* + *),
  .rn-nested > :global(* + *) {
    margin-top: 9px;
  }

  .rn-heading.rn-section-gap {
    margin-top: 14px;
    padding-top: 12px;
    border-top: 1px solid var(--border-hairline);
  }

  .rn-rule {
    border: 0;
    border-top: 1px solid var(--border-hairline);
    margin: 12px 0;
  }

  .rn-heading + :global(*),
  .rn-rule + :global(*) {
    margin-top: 0;
  }
</style>
