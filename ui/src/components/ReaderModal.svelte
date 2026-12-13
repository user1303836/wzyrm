<script lang="ts">
  import type { LinkEmbed } from '../lib/types';
  import { resolveAssetUrl } from '../lib/api';
  import Icon from './Icon.svelte';

  let {
    link,
    onClose
  }: {
    link: LinkEmbed | null;
    onClose: () => void;
  } = $props();

  let copied = $state(false);

  type InlineToken =
    | { kind: 'text'; value: string }
    | { kind: 'bold'; value: string }
    | { kind: 'italic'; value: string }
    | { kind: 'code'; value: string }
    | { kind: 'link'; text: string; url: string };

  type MdBlock =
    | { kind: 'heading'; level: number; text: string }
    | { kind: 'paragraph'; text: string }
    | { kind: 'blockquote'; text: string }
    | { kind: 'code'; lang: string; content: string }
    | { kind: 'ul'; items: string[] }
    | { kind: 'ol'; items: string[] }
    | { kind: 'hr' };

  function parseInline(src: string): InlineToken[] {
    const out: InlineToken[] = [];
    const re = /(`[^`]+`|\*\*[^*]+\*\*|__[^_]+__|\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)|\*[^*\s][^*]*\*)/g;
    let last = 0;
    for (const m of src.matchAll(re)) {
      const idx = m.index ?? 0;
      if (idx > last) out.push({ kind: 'text', value: src.slice(last, idx) });
      const raw = m[0];
      if (raw.startsWith('`') && raw.endsWith('`')) {
        out.push({ kind: 'code', value: raw.slice(1, -1) });
      } else if ((raw.startsWith('**') && raw.endsWith('**')) || (raw.startsWith('__') && raw.endsWith('__'))) {
        out.push({ kind: 'bold', value: raw.slice(2, -2) });
      } else if (raw.startsWith('[') && m[2] && m[3]) {
        out.push({ kind: 'link', text: m[2], url: m[3] });
      } else if (raw.startsWith('*') && raw.endsWith('*')) {
        out.push({ kind: 'italic', value: raw.slice(1, -1) });
      } else {
        out.push({ kind: 'text', value: raw });
      }
      last = idx + raw.length;
    }
    if (last < src.length) out.push({ kind: 'text', value: src.slice(last) });
    return out;
  }

  function parseMarkdown(md: string): MdBlock[] {
    const lines = md.replace(/\r\n/g, '\n').split('\n');
    const blocks: MdBlock[] = [];
    let i = 0;

    while (i < lines.length) {
      const line = lines[i];
      const trimmed = line.trim();

      if (!trimmed) {
        i++;
        continue;
      }

      if (trimmed.startsWith('```')) {
        const lang = trimmed.slice(3).trim();
        const codeLines: string[] = [];
        i++;
        while (i < lines.length && !lines[i].trim().startsWith('```')) {
          codeLines.push(lines[i]);
          i++;
        }
        i++;
        blocks.push({ kind: 'code', lang, content: codeLines.join('\n') });
        continue;
      }

      if (/^(-{3,}|\*{3,}|_{3,})$/.test(trimmed)) {
        blocks.push({ kind: 'hr' });
        i++;
        continue;
      }

      const hMatch = trimmed.match(/^(#{1,6})\s+(.+)$/);
      if (hMatch) {
        blocks.push({ kind: 'heading', level: hMatch[1].length, text: hMatch[2].trim() });
        i++;
        continue;
      }

      if (trimmed.startsWith('>')) {
        const qLines: string[] = [];
        while (i < lines.length && lines[i].trim().startsWith('>')) {
          qLines.push(lines[i].trim().replace(/^>\s?/, ''));
          i++;
        }
        blocks.push({ kind: 'blockquote', text: qLines.join(' ') });
        continue;
      }

      if (/^[-*+]\s+/.test(trimmed)) {
        const items: string[] = [];
        while (i < lines.length && /^[-*+]\s+/.test(lines[i].trim())) {
          items.push(lines[i].trim().replace(/^[-*+]\s+/, ''));
          i++;
        }
        blocks.push({ kind: 'ul', items });
        continue;
      }

      if (/^\d+\.\s+/.test(trimmed)) {
        const items: string[] = [];
        while (i < lines.length && /^\d+\.\s+/.test(lines[i].trim())) {
          items.push(lines[i].trim().replace(/^\d+\.\s+/, ''));
          i++;
        }
        blocks.push({ kind: 'ol', items });
        continue;
      }

      const pLines: string[] = [trimmed];
      i++;
      while (i < lines.length) {
        const t = lines[i].trim();
        if (
          !t ||
          /^#{1,6}\s+/.test(t) ||
          t.startsWith('```') ||
          t.startsWith('>') ||
          /^(-{3,}|\*{3,}|_{3,})$/.test(t) ||
          /^[-*+]\s+/.test(t) ||
          /^\d+\.\s+/.test(t)
        ) {
          break;
        }
        pLines.push(t);
        i++;
      }
      blocks.push({ kind: 'paragraph', text: pLines.join(' ') });
    }

    return blocks;
  }

  const blocks = $derived(link?.article_markdown ? parseMarkdown(link.article_markdown) : []);

  async function copyMarkdown() {
    if (!link?.article_markdown) return;
    try {
      await navigator.clipboard.writeText(link.article_markdown);
      copied = true;
      setTimeout(() => (copied = false), 1500);
    } catch {}
  }

  function handleKeydown(e: KeyboardEvent) {
    if (!link) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      onClose();
    }
  }
</script>

<svelte:window onkeydown={handleKeydown} />

{#if link}
  <div
    class="fixed inset-0 z-50 bg-[var(--bg-overlay)] flex items-center justify-center p-4"
    role="dialog"
    aria-modal="true"
    aria-label={link.title || link.domain}
  >
    <button type="button" aria-label="Close" onclick={onClose} class="fixed inset-0 cursor-default"></button>

    <div
      data-wzyrm-part="reader"
      class="relative z-10 w-full max-w-[740px] max-h-[86vh] rounded-xl bg-[var(--bg-elevated)] border border-[var(--border-subtle)] flex flex-col overflow-hidden animate-item-in"
      style="box-shadow: var(--shadow-popover);"
    >
      <div class="h-12 px-4 border-b border-[var(--border-hairline)] flex items-center justify-between gap-3 shrink-0">
        <div class="flex items-center gap-2 min-w-0">
          {#if link.favicon_url}
            <img src={resolveAssetUrl(link.favicon_url)} alt="" class="w-4 h-4 rounded-xs object-contain shrink-0" />
          {:else}
            <Icon name="book-open" size={14} class="text-[var(--ink-muted)]" />
          {/if}
          <span class="font-mono-meta text-[11.5px] text-[var(--ink-muted)] truncate">{link.domain}</span>
        </div>

        <div class="flex items-center gap-1.5 shrink-0">
          <button
            type="button"
            onclick={copyMarkdown}
            class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition cursor-pointer"
          >
            <Icon name={copied ? 'check' : 'copy'} size={12} />
            <span>{copied ? 'Copied' : 'Copy Markdown'}</span>
          </button>
          <a
            href={link.canonical_url || link.url}
            target="_blank"
            rel="noopener noreferrer"
            class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] inline-flex items-center gap-1 transition"
          >
            <Icon name="external-link" size={12} />
            <span>Source</span>
          </a>
          <button
            type="button"
            onclick={onClose}
            class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
            aria-label="Close reader"
          >
            <Icon name="x" size={15} />
          </button>
        </div>
      </div>

      <div class="flex-1 overflow-y-auto overflow-x-hidden px-5 sm:px-10 py-7">
        <article class="max-w-[65ch] mx-auto min-w-0 space-y-4 text-[14.5px] leading-[1.7] text-[var(--ink-primary)] break-words [overflow-wrap:anywhere]">
          {#if link.title}
            <header class="pb-4 border-b border-[var(--border-hairline)] space-y-1.5">
              <h1 class="text-[21px] font-semibold tracking-[-0.02em] leading-[1.28] text-[var(--ink-primary)]">
                {link.title}
              </h1>
              {#if link.description}
                <p class="text-[13.5px] leading-[1.55] text-[var(--ink-secondary)]">{link.description}</p>
              {/if}
            </header>
          {/if}

          {#each blocks as block}
            {#if block.kind === 'heading'}
              {#if block.level === 1}
                <h2 class="text-[18px] font-semibold tracking-[-0.015em] pt-3 text-[var(--ink-primary)]">{block.text}</h2>
              {:else if block.level === 2}
                <h3 class="text-[16px] font-semibold tracking-[-0.01em] pt-2.5 text-[var(--ink-primary)]">{block.text}</h3>
              {:else}
                <h4 class="text-[14.5px] font-semibold pt-2 text-[var(--ink-primary)]">{block.text}</h4>
              {/if}
            {:else if block.kind === 'paragraph'}
              <p class="text-[var(--ink-primary)]">
                {#each parseInline(block.text) as tok}
                  {#if tok.kind === 'bold'}
                    <strong class="font-semibold">{tok.value}</strong>
                  {:else if tok.kind === 'italic'}
                    <em>{tok.value}</em>
                  {:else if tok.kind === 'code'}
                    <code class="font-mono-meta text-[12.5px] px-1.5 py-0.5 rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)]">
                      {tok.value}
                    </code>
                  {:else if tok.kind === 'link'}
                    <a
                      href={tok.url}
                      target="_blank"
                      rel="noopener noreferrer"
                      class="text-[var(--accent)] hover:text-[var(--accent-hover)] hover:underline underline-offset-2 break-all"
                    >
                      {tok.text}
                    </a>
                  {:else}
                    {tok.value}
                  {/if}
                {/each}
              </p>
            {:else if block.kind === 'blockquote'}
              <blockquote class="border-l-2 border-[var(--border-strong)] pl-4 py-0.5 text-[var(--ink-secondary)] italic">
                {block.text}
              </blockquote>
            {:else if block.kind === 'code'}
              <pre class="p-3.5 rounded-lg bg-[var(--bg-subtle)] border border-[var(--border-hairline)] overflow-x-auto font-mono-meta text-[12px] leading-[1.55] text-[var(--ink-primary)]"><code>{block.content}</code></pre>
            {:else if block.kind === 'ul'}
              <ul class="list-disc pl-5 space-y-1.5 text-[var(--ink-primary)]">
                {#each block.items as li}
                  <li>
                    {#each parseInline(li) as tok}
                      {#if tok.kind === 'bold'}
                        <strong class="font-semibold">{tok.value}</strong>
                      {:else if tok.kind === 'italic'}
                        <em>{tok.value}</em>
                      {:else if tok.kind === 'code'}
                        <code class="font-mono-meta text-[12.5px] px-1 py-0.5 rounded-sm bg-[var(--bg-subtle)]">{tok.value}</code>
                      {:else if tok.kind === 'link'}
                        <a href={tok.url} target="_blank" rel="noopener noreferrer" class="text-[var(--accent)] hover:text-[var(--accent-hover)] hover:underline">
                          {tok.text}
                        </a>
                      {:else}
                        {tok.value}
                      {/if}
                    {/each}
                  </li>
                {/each}
              </ul>
            {:else if block.kind === 'ol'}
              <ol class="list-decimal pl-5 space-y-1.5 text-[var(--ink-primary)]">
                {#each block.items as li}
                  <li>
                    {#each parseInline(li) as tok}
                      {#if tok.kind === 'bold'}
                        <strong class="font-semibold">{tok.value}</strong>
                      {:else if tok.kind === 'italic'}
                        <em>{tok.value}</em>
                      {:else if tok.kind === 'code'}
                        <code class="font-mono-meta text-[12.5px] px-1 py-0.5 rounded-sm bg-[var(--bg-subtle)]">{tok.value}</code>
                      {:else if tok.kind === 'link'}
                        <a href={tok.url} target="_blank" rel="noopener noreferrer" class="text-[var(--accent)] hover:text-[var(--accent-hover)] hover:underline">
                          {tok.text}
                        </a>
                      {:else}
                        {tok.value}
                      {/if}
                    {/each}
                  </li>
                {/each}
              </ol>
            {:else if block.kind === 'hr'}
              <hr class="border-0 border-t border-[var(--border-hairline)] my-4" />
            {/if}
          {/each}
        </article>
      </div>
    </div>
  </div>
{/if}
