<script lang="ts">
  import type { SavedLink } from '../lib/saveFeedback';
  import SaveNotice from './SaveNotice.svelte';
  import RichText from './RichText.svelte';
  import { articleContent, articleRepresentation } from '../lib/article';
  import { ensureLinkMediaCached, resolvedLinkEmbed } from '../lib/articleMedia.svelte';
  import { autofocus, escape, focusPanel, overlayDrag } from '../lib/focus';
  import type { Item, LinkEmbed, MatchContext } from '../lib/types';
  import { highlightPassageChecked } from '../lib/quickFind';
  import { resolveAssetUrl, savePiece } from '../lib/api';
  import { copyTextWithFallback } from '../lib/assetActions';
  import { quoteRange } from '../lib/quoteRange';
  import { readingPosition, saveReadingPosition } from '../lib/readingPosition';
  import { copyFeedback } from '../lib/copyFeedback';
  import type { Quote } from '../lib/pieces';
  import Icon from './Icon.svelte';

  let {
    link, libraryId, quote, highlightQuery, channel, onSaved, onItemUpdated, onClose
  }: {
    link: LinkEmbed | null;
    libraryId: string | null;
    quote: Quote | null;
    highlightQuery?: MatchContext;
    channel?: string;
    onSaved: (item: Item) => SavedLink;
    onItemUpdated?: (item: Item) => void;
    onClose: () => void;
  } = $props();

  const activeLink = $derived(link ? resolvedLinkEmbed(link) : null);
  const activeLinkId = $derived(activeLink?.id ?? null);

  let article = $state<HTMLElement>();
  let articleBody = $state<HTMLElement>();
  let showSavedText = $state(false);
  let matchStatus = $state<'idle' | 'verified' | 'missing' | 'ambiguous'>('idle');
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
    if (activeLink) {
      ensureLinkMediaCached(activeLink, (item) => onItemUpdated?.(item));
    }
  });

  $effect.pre(() => {
    void activeLinkId;
    void highlightQuery;
    showSavedText = false;
    matchStatus = 'idle';
  });

  $effect(() => {
    if (!article || !activeLinkId) return;
    const scroller = article.parentElement!;
    const library = libraryId;
    const id = activeLinkId;
    const savedMode = viewingSavedText;
    scroller.scrollTop = readingPosition(library, id, { highlightQuery, quote });
    document.addEventListener('selectionchange', trackSelection);
    window.addEventListener('resize', trackSelection);
    scroller.addEventListener('scroll', trackSelection);
    let clearMatch: (() => void) | undefined;
    if (highlightQuery && !quote && articleBody) {
      const checked = highlightPassageChecked(articleBody, highlightQuery, scroller, 'search-match');
      matchStatus = checked.status;
      clearMatch = checked.clear;
    } else {
      matchStatus = 'idle';
    }
    void savedMode;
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

  const content = $derived(activeLink ? articleContent(activeLink) : null);
  const representation = $derived(activeLink ? articleRepresentation(activeLink, showSavedText) : null);
  const viewingSavedText = $derived(Boolean(showSavedText && representation?.hasSavedText));

  async function copyText(event: MouseEvent, text?: string) {
    if (!text) return;
    const done = copyFeedback(event);
    if (await copyTextWithFallback(text, link?.item_id)) done();
    else feedback('Copy failed');
  }
</script>

{#if link && content}
  <div
    class="fixed inset-0 z-50 bg-[var(--bg-overlay)] flex items-center justify-center p-4"
    role="dialog"
    aria-modal="true"
    data-history-overlay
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
            onclick={(e) => copyText(e, representation?.copyText)}
            aria-label={representation?.copyLabel ?? 'Copy Saved Text'}
            class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition cursor-pointer"
          >
            <Icon name="copy" size={12} />
            <span>{representation?.copyLabel ?? 'Copy Saved Text'}</span>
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

      {#if highlightQuery && !quote && (viewingSavedText || matchStatus === 'missing' || matchStatus === 'ambiguous')}
        <div class="match-banner" role="status" data-reader-match-status={viewingSavedText ? 'saved-text' : matchStatus}>
          <div class="match-banner-copy">
            <Icon name="file-text" size={14} class="text-[var(--ink-muted)] shrink-0" />
            <span>
              {#if viewingSavedText}
                Showing saved plain text that matched.
              {:else if matchStatus === 'ambiguous'}
                Matched passage appears multiple times in this view.
              {:else if representation?.canToggleSavedText}
                Matched text is not shown in this formatted Markdown view.
              {:else}
                Matched passage is no longer in this archived view.
              {/if}
            </span>
          </div>
          {#if representation?.canToggleSavedText}
            <button
              type="button"
              class="match-banner-action"
              onclick={() => { showSavedText = !viewingSavedText; }}
            >
              {viewingSavedText ? 'Show formatted Markdown' : 'Show saved text that matched'}
            </button>
          {/if}
        </div>
      {/if}

      <div tabindex="-1" use:autofocus class="flex-1 overflow-y-auto overflow-x-hidden px-5 sm:px-10 py-7">
        <article bind:this={article} class="select-text mx-auto min-w-0 text-[var(--ink-primary)] [overflow-wrap:anywhere]">
          {#if link.title}
            <header>
              <h1>{link.title}</h1>
              {#if content.paper}
                {#if content.paper.authors}<p>{content.paper.authors}</p>{/if}
                <p class="font-mono-meta">{content.paper.detail}</p>
              {:else if content.summary}
                <p>{content.summary}</p>
              {/if}
            </header>
          {/if}
          <div bind:this={articleBody} data-reader-representation={viewingSavedText ? 'saved-text' : representation?.kind === 'markdown' ? 'markdown' : 'saved-text'}>
            {#if viewingSavedText && activeLink?.article_text}
              <div class="saved-plain-text">{activeLink.article_text}</div>
            {:else}
              <RichText body={content.paper ? content.blocks.slice(1) : content.blocks} itemId={link.item_id} article="reader" media={activeLink?.media} />
            {/if}
          </div>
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
  header { margin-bottom: 20px; }
  h1 {
    font-size: 24px;
    font-weight: 600;
    line-height: 1.25;
    letter-spacing: -.02em;
    text-wrap: balance;
  }
  header p { margin-top: 8px; font-size: 14px; line-height: 1.55; color: var(--ink-secondary); text-wrap: pretty; }
  .quote-bar, .feedback { position: fixed; z-index: 20; transform: translateX(-50%); display: flex; padding: 3px; border: 1px solid var(--border-subtle); border-radius: var(--radius-card); background: var(--bg-elevated); color: var(--ink-primary); box-shadow: var(--shadow-toolbar); font-size: 12px; }
  .quote-bar button { display: flex; gap: 5px; align-items: center; padding: 5px 9px; white-space: nowrap; cursor: pointer; border-radius: var(--radius-control); }
  .quote-bar button:hover { background: var(--bg-hover); }
  .feedback { left: 50%; bottom: 4vh; padding: 6px 12px; }
  .match-banner {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
    padding: 8px 16px;
    border-bottom: 1px solid var(--border-hairline);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    font-size: 12.5px;
    line-height: 1.4;
    flex-shrink: 0;
  }
  .match-banner-copy {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .match-banner-action {
    padding: 4px 10px;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 12px;
    font-weight: 500;
    cursor: pointer;
    white-space: nowrap;
    transition: border-color 120ms ease, background-color 120ms ease;
  }
  .match-banner-action:hover {
    border-color: var(--border-strong);
    background: var(--bg-hover);
  }
  .saved-plain-text {
    white-space: pre-wrap;
    font-size: 15px;
    line-height: 1.7;
    color: var(--ink-primary);
  }
  :global(::highlight(reader-quote)) { background-color: var(--accent-soft-hover); color: var(--ink-primary); }
</style>
