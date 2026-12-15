<script lang="ts">
  import type { SavedLink } from '../lib/saveFeedback';
  import SaveNotice from './SaveNotice.svelte';
  import { autofocus, escape, focusPanel, overlayDrag } from '../lib/focus';
  import type { Item, LinkEmbed, MatchContext } from '../lib/types';
  import { highlightPassage } from '../lib/quickFind';
  import { resolveAssetUrl, savePiece } from '../lib/api';
  import { copyTextWithFallback } from '../lib/assetActions';
  import { quoteRange } from '../lib/quoteRange';
  import { readingPosition, saveReadingPosition } from '../lib/readingPosition';
  import { copyFeedback } from '../lib/copyFeedback';
  import type { Quote } from '../lib/pieces';
  import Icon from './Icon.svelte';

  let {
    link, libraryId, quote, highlightQuery, channel, onSaved, onClose
  }: {
    link: LinkEmbed | null;
    libraryId: string | null;
    quote: Quote | null;
    highlightQuery?: MatchContext;
    channel?: string;
    onSaved: (item: Item) => SavedLink;
    onClose: () => void;
  } = $props();

  let article = $state<HTMLElement>();
  let selection = $state<{ text: string; offset: number; x: number; y: number } | null>(null);
  let busy = $state(false);
  let message = $state<string | SavedLink>('');
  let timer: ReturnType<typeof setTimeout>;

  function feedback(text: string | SavedLink) {
    message = text;
    clearTimeout(timer);
    timer = setTimeout(() => { message = ''; }, typeof text === 'string' ? 2400 : 7000);
  }

  function trackSelection() {
    const sel = window.getSelection();
    selection = null;
    if (!article || !sel?.rangeCount || sel.isCollapsed) return;
    const range = sel.getRangeAt(0);
    const text = sel.toString().trim();
    if (!text || !article.contains(range.commonAncestorContainer)) return;
    const bounds = range.getBoundingClientRect();
    const viewport = article.parentElement!.getBoundingClientRect();
    if (bounds.bottom < viewport.top || bounds.top > viewport.bottom) return;
    const prefix = range.cloneRange();
    prefix.selectNodeContents(article);
    prefix.setEnd(range.startContainer, range.startOffset);
    selection = {
      text, offset: prefix.toString().length,
      x: Math.max(135, Math.min(window.innerWidth - 135, bounds.left + bounds.width / 2)),
      y: bounds.top >= viewport.top + 46 ? bounds.top - 43 : Math.min(viewport.bottom - 38, bounds.bottom + 7)
    };
  }

  $effect(() => {
    if (!article || !link) return;
    const scroller = article.parentElement!;
    const library = libraryId;
    const id = link.id;
    scroller.scrollTop = readingPosition(library, id, { highlightQuery, quote });
    document.addEventListener('selectionchange', trackSelection);
    window.addEventListener('resize', trackSelection);
    scroller.addEventListener('scroll', trackSelection);
    const clearMatch = highlightQuery && !quote && highlightPassage(article, highlightQuery, scroller, 'search-match');
    if (quote) {
      const range = quoteRange(article, quote.quote, quote.quote_offset);
      if (range) {
        if (CSS.highlights && typeof Highlight !== 'undefined') {
          CSS.highlights.set('reader-quote', new Highlight(range));
        } else {
          const sel = window.getSelection();
          sel?.removeAllRanges();
          sel?.addRange(range);
        }
        const bounds = range.getBoundingClientRect();
        const viewport = scroller.getBoundingClientRect();
        scroller.scrollTop += bounds.top - viewport.top - Math.max(12, (viewport.height - bounds.height) / 2);
      } else feedback('This passage has changed.');
    }
    let last = scroller.scrollTop;
    let current = last;
    let pending: ReturnType<typeof setTimeout>;
    function flush() {
      clearTimeout(pending);
      if (scroller.isConnected) current = scroller.scrollTop;
      if (last === current) return;
      last = current;
      saveReadingPosition(library, id, last);
    }
    function schedule() {
      current = scroller.scrollTop;
      clearTimeout(pending);
      pending = setTimeout(flush, 150);
    }
    scroller.addEventListener('scroll', schedule, { passive: true });
    window.addEventListener('pagehide', flush);
    return () => {
      scroller.removeEventListener('scroll', schedule);
      window.removeEventListener('pagehide', flush);
      flush();
      clearTimeout(timer);
      if (clearMatch) clearMatch();
      message = '';
      selection = null;
      CSS.highlights?.delete('reader-quote');
      document.removeEventListener('selectionchange', trackSelection);
      window.removeEventListener('resize', trackSelection);
      scroller.removeEventListener('scroll', trackSelection);
    };
  });

  async function saveHighlight() {
    if (!selection || !link || busy) return;
    busy = true;
    const id = link.id;
    try {
      const item = await savePiece(channel, {
        derived_kind: 'article_quote', source_item_id: link.item_id, source_url: link.canonical_url || link.url,
        source_title: link.title || link.domain || link.url, quote: selection.text, quote_offset: selection.offset
      });
      const notice = onSaved(item);
      if (link?.id === id) {
        window.getSelection()?.removeAllRanges();
        selection = null;
        feedback(notice);
      }
    } catch (err) {
      if (link?.id === id) feedback(err instanceof Error ? err.message : 'Could not save highlight.');
    } finally {
      busy = false;
    }
  }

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

  const blocks = $derived(parseMarkdown(link?.article_markdown || link?.article_text || ''));

  async function copyText(event: MouseEvent, text?: string) {
    if (!text) return;
    const done = copyFeedback(event);
    if (await copyTextWithFallback(text, link?.item_id)) done();
    else feedback('Copy failed');
  }
</script>

{#if link}
  <div
    class="fixed inset-0 z-50 bg-[var(--bg-overlay)] flex items-center justify-center p-4"
    role="dialog"
    aria-modal="true"
    aria-label={link.title || link.domain}
  >
    <button type="button" aria-label="Close" onclick={onClose} use:overlayDrag class="fixed inset-0 cursor-default"></button>

    <div
      data-wzyrm-part="reader"
      tabindex="-1"
      use:focusPanel
      use:escape={onClose}
      class="relative z-10 w-full max-w-[740px] max-h-[86vh] rounded-xl bg-[var(--bg-elevated)] border border-[var(--border-subtle)] flex flex-col overflow-hidden animate-item-in"
      style="box-shadow: var(--shadow-popover);"
    >
      <div data-tauri-drag-region class="h-12 px-4 border-b border-[var(--border-hairline)] flex items-center justify-between gap-3 shrink-0">
        <div class="flex items-center gap-2 min-w-0">
          {#if link.favicon_url}
            <img src={resolveAssetUrl(link.favicon_url)} alt="" class="favicon w-4 h-4 shrink-0" />
          {:else}
            <Icon name="book-open" size={14} class="text-[var(--ink-muted)]" />
          {/if}
          <span class="font-mono-meta text-[11.5px] text-[var(--ink-muted)] truncate">{link.domain}</span>
        </div>

        <div class="flex items-center gap-1.5 shrink-0">
          <button
            type="button"
            onclick={(e) => copyText(e, link?.article_markdown || link?.article_text)}
            class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition cursor-pointer"
          >
            <Icon name="copy" size={12} />
            <span>{link.article_markdown ? 'Copy Markdown' : 'Copy Text'}</span>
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
            aria-label="Close reader" data-shortcut="Esc"
          >
            <Icon name="x" size={15} />
          </button>
        </div>
      </div>

      <div tabindex="-1" use:autofocus class="flex-1 overflow-y-auto overflow-x-hidden px-5 sm:px-10 py-7">
        <article bind:this={article} class="select-text max-w-[65ch] mx-auto min-w-0 space-y-4 text-[14.5px] leading-[1.7] text-[var(--ink-primary)] break-words [overflow-wrap:anywhere]">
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
                    <code class="font-mono-meta text-[12.5px]">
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
                        <code class="font-mono-meta text-[12.5px]">{tok.value}</code>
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
                        <code class="font-mono-meta text-[12.5px]">{tok.value}</code>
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
    {#if selection}
      <div class="quote-bar" role="group" aria-label="Selected text" style:left={selection.x + 'px'} style:top={selection.y + 'px'}>
        <button type="button" onmousedown={(e) => e.preventDefault()}
          onclick={(e) => copyText(e, selection?.text)}>
          <Icon name="copy" size={13} /> Copy Quote
        </button>
        <button type="button" onmousedown={(e) => e.preventDefault()} disabled={busy} onclick={saveHighlight}>
          <Icon name="bookmark" size={13} /> Save Highlight
        </button>
      </div>
    {/if}
    {#if message}<div class="feedback" role="status"><SaveNotice notice={message} /></div>{/if}
  </div>
{/if}

<style>
  article :is(h1, h2, h3, h4) { text-wrap: balance; }
  article :is(h2, h3, h4) {
    line-height: 1.3;
    margin-block-end: 8px;
  }
  header p { text-wrap: pretty; }
  .quote-bar, .feedback { position: fixed; z-index: 20; transform: translateX(-50%); display: flex; padding: 3px; border: 1px solid var(--border-subtle); border-radius: var(--radius-card); background: var(--bg-elevated); color: var(--ink-primary); box-shadow: var(--shadow-toolbar); font-size: 12px; }
  .quote-bar button { display: flex; gap: 5px; align-items: center; padding: 5px 9px; white-space: nowrap; cursor: pointer; border-radius: var(--radius-control); }
  .quote-bar button:hover { background: var(--bg-hover); }
  .feedback { left: 50%; bottom: 4vh; padding: 6px 12px; }
  :global(::highlight(reader-quote)) { background-color: var(--accent-soft-hover); color: var(--ink-primary); }
</style>
