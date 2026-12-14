<script lang="ts">
  import type { Attachment, Channel, Item } from '../lib/types';
  import { resolveAssetUrl, searchItems } from '../lib/api';
  import { fileExtension, formatBytes, formatDuration, formatRelativeDate } from '../lib/format';
  import { isMacPlatform } from '../lib/hotkeys';
  import {
    beginNativePointerDrag,
    isTauri,
    prewarmDragAttachments,
    setBrowserAttachmentDragData
  } from '../lib/native';
  import FileTypeIcon from './FileTypeIcon.svelte';
  import Icon from './Icon.svelte';

  let {
    open,
    scopeChannelSlug = null,
    initialQuery = '',
    channels,
    recentItems = [],
    onClose,
    onSelectChannel,
    onSelectItem,
    onCopyItem,
    onDownloadAttachment,
    onPinView,
    onDragError
  }: {
    open: boolean;
    scopeChannelSlug?: string | null;
    initialQuery?: string;
    channels: Channel[];
    recentItems?: Item[];
    onClose: () => void;
    onSelectChannel: (slug: string) => void;
    onSelectItem: (item: Item) => void;
    onCopyItem: (item: Item) => void;
    onDownloadAttachment: (att: Attachment) => void;
    onPinView?: (name: string, query: string) => Promise<void>;
    onDragError?: (msg: string) => void;
  } = $props();

  let query = $state('');
  let activeScope = $state<string | null>(null);
  let serverResults = $state.raw<Item[]>([]);
  let loading = $state(false);
  let selectedIdx = $state(0);
  let pinningView = $state(false);
  let pinViewName = $state('');
  let inputEl: HTMLInputElement | undefined = $state();
  let listEl: HTMLDivElement | undefined = $state();
  let scrollFrame: number | undefined;

  const scopedQuery = $derived.by(() => {
    const raw = query.trim();
    if (!raw) return '';
    return activeScope && !raw.includes('in:') ? `in:${activeScope} ${raw}` : raw;
  });

  const inTauri = isTauri();
  const modLabel = isMacPlatform ? '⌘' : 'Ctrl+';

  const quickChips = [
    'type:image',
    'type:audio',
    'type:video',
    'type:link',
    'type:file',
    'type:tab_dump',
    'date:today',
    'after:7d',
    'pinned:true'
  ];

  // Reset / focus on open
  $effect(() => {
    if (open) {
      activeScope = scopeChannelSlug ?? null;
      query = initialQuery || '';
      selectedIdx = 0;
      pinningView = false;
      pinViewName = '';
      const focusTimer = setTimeout(() => {
        inputEl?.focus();
        if (initialQuery && inputEl) {
          inputEl.setSelectionRange(initialQuery.length, initialQuery.length);
        }
      }, 10);
      return () => {
        clearTimeout(focusTimer);
        if (scrollFrame !== undefined) cancelAnimationFrame(scrollFrame);
        scrollFrame = undefined;
      };
    } else {
      query = '';
      serverResults = [];
      selectedIdx = 0;
      loading = false;
      pinningView = false;
      pinViewName = '';
    }
  });

  // Extract plain highlight terms (exclude filter tokens like type:image or in:#foo)
  const highlightPattern = $derived.by(() => {
    const terms = query
      .trim()
      .split(/\s+/)
      .filter((t) => t.length >= 2 && !t.includes(':'))
      .map((t) => t.replace(/^#/, ''));
    if (!terms.length) return null;
    const escaped = terms.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
    return new RegExp(`(${escaped.join('|')})`, 'gi');
  });

  function splitHighlight(text: string, pattern: RegExp | null): { text: string; hit: boolean }[] {
    if (!text || !pattern) return [{ text, hit: false }];
    const parts = text.split(pattern);
    const out: { text: string; hit: boolean }[] = [];
    for (let i = 0; i < parts.length; i++) {
      if (!parts[i]) continue;
      out.push({ text: parts[i], hit: i % 2 === 1 });
    }
    return out;
  }

  // Instant 0ms local matches over channels
  const matchingChannels = $derived.by(() => {
    const q = query.trim().toLowerCase();
    if (!q || q.includes(':') || activeScope) return [];
    return channels
      .filter((c) => c.slug.toLowerCase().includes(q) || c.name.toLowerCase().includes(q))
      .slice(0, 4);
  });

  // Instant 0ms local matches over cached recentItems before server FTS5 arrives
  const instantLocalItems = $derived.by(() => {
    const q = query.trim().toLowerCase();
    if (q.includes(':')) return [];

    const matches: Item[] = [];
    for (const it of recentItems) {
      if (activeScope && it.channel_slug !== activeScope) continue;
      if (
        !q ||
        it.body?.toLowerCase().includes(q) ||
        it.attachments?.some((a) => a.filename.toLowerCase().includes(q)) ||
        it.links?.some((l) => l.title?.toLowerCase().includes(q) || l.domain.toLowerCase().includes(q)) ||
        it.tags?.some((t) => t.name.toLowerCase().includes(q))
      ) {
        matches.push(it);
        if (matches.length === 12) break;
      }
    }
    return matches;
  });

  const displayedItems = $derived.by(() => {
    if (!query.trim()) return instantLocalItems;
    const seen = new Set<string>();
    const merged: Item[] = [];
    for (const it of serverResults) {
      if (!seen.has(it.id)) {
        seen.add(it.id);
        merged.push(it);
      }
    }
    for (const it of instantLocalItems) {
      if (!seen.has(it.id)) {
        seen.add(it.id);
        merged.push(it);
      }
    }
    return merged;
  });

  // Debounced server FTS5 search (90ms)
  $effect(() => {
    if (!open) return;
    const effectiveQuery = scopedQuery;
    if (!effectiveQuery) {
      serverResults = [];
      loading = false;
      return;
    }

    loading = true;
    let controller: AbortController | undefined;
    const timer = setTimeout(async () => {
      controller = new AbortController();
      const { signal } = controller;
      try {
        const res = await searchItems(effectiveQuery, 40, signal);
        if (!signal.aborted) {
          serverResults = res;
          selectedIdx = 0;
        }
      } catch {
        if (!signal.aborted) serverResults = [];
      } finally {
        if (!signal.aborted) loading = false;
        controller = undefined;
      }
    }, 90);

    return () => {
      clearTimeout(timer);
      controller?.abort();
    };
  });

  function scrollActiveIntoView() {
    if (scrollFrame !== undefined) cancelAnimationFrame(scrollFrame);
    scrollFrame = requestAnimationFrame(() => {
      scrollFrame = undefined;
      const el = listEl?.querySelector<HTMLElement>(`[data-qf-idx="${selectedIdx}"]`);
      el?.scrollIntoView({ block: 'nearest' });
    });
  }

  async function submitPinView(e: SubmitEvent) {
    e.preventDefault();
    if (!onPinView || !scopedQuery) return;
    const name = pinViewName.trim() || scopedQuery.slice(0, 32);
    await onPinView(name, scopedQuery);
    pinningView = false;
    pinViewName = '';
  }

  function appendChip(chip: string) {
    query = query.trim() ? `${query.trim()} ${chip} ` : `${chip} `;
    inputEl?.focus();
  }

  function activeItem(): Item | null {
    const idx = selectedIdx - matchingChannels.length;
    if (idx < 0 || idx >= displayedItems.length) return null;
    return displayedItems[idx];
  }

  function handleKeydown(e: KeyboardEvent) {
    const total = matchingChannels.length + displayedItems.length;

    if (e.key === 'Escape') {
      e.preventDefault();
      onClose();
      return;
    }

    if (e.key === 'Backspace' && query === '' && activeScope) {
      e.preventDefault();
      activeScope = null;
      return;
    }

    if (e.key === 'ArrowDown' && total > 0) {
      e.preventDefault();
      selectedIdx = (selectedIdx + 1) % total;
      scrollActiveIntoView();
      return;
    }

    if (e.key === 'ArrowUp' && total > 0) {
      e.preventDefault();
      selectedIdx = (selectedIdx - 1 + total) % total;
      scrollActiveIntoView();
      return;
    }

    if (e.key === 'Enter' && total > 0) {
      e.preventDefault();
      if (selectedIdx < matchingChannels.length) {
        onSelectChannel(matchingChannels[selectedIdx].slug);
        onClose();
      } else {
        const it = activeItem();
        if (it) {
          onSelectItem(it);
          onClose();
        }
      }
      return;
    }

    // Direct 1-keystroke Copy (Mod+C when input has no text selection)
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'c') {
      const hasInputSelection =
        inputEl && inputEl.selectionStart !== null && inputEl.selectionEnd !== null && inputEl.selectionStart !== inputEl.selectionEnd;
      if (!hasInputSelection) {
        const it = activeItem();
        if (it) {
          e.preventDefault();
          onCopyItem(it);
        }
      }
      return;
    }

    // Direct 1-keystroke Download / Export (Mod+D)
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'd') {
      const it = activeItem();
      const att = it?.attachments?.[0];
      if (att && !att.source_offline) {
        e.preventDefault();
        onDownloadAttachment(att);
      }
    }
  }

  function primaryLabel(it: Item): string {
    if (it.body?.trim()) return it.body.trim().replace(/\s+/g, ' ');
    if (it.links?.[0]?.title) return it.links[0].title;
    if (it.attachments?.[0]?.filename) return it.attachments[0].filename;
    if (it.links?.[0]?.url) return it.links[0].url;
    return '(item)';
  }
</script>

{#if open}
  <div
    class="fixed inset-0 z-50 bg-[var(--bg-overlay)] flex items-start justify-center pt-[9vh] px-4"
    role="dialog"
    aria-modal="true"
    aria-label="Quick Find"
  >
    <button type="button" aria-label="Close" onclick={onClose} class="fixed inset-0 cursor-default"></button>

    <div
      data-wzyrm-part="quick-find"
      class="relative z-10 w-full max-w-2xl rounded-xl bg-[var(--bg-elevated)] border border-[var(--border-subtle)] overflow-hidden flex flex-col max-h-[76vh] animate-item-in"
      style="box-shadow: var(--shadow-popover);"
    >
      <!-- Search input bar -->
      <div class="p-3 border-b border-[var(--border-hairline)]">
        <div class="flex items-center gap-2">
          <Icon name="search" size={16} class="text-[var(--ink-muted)]" />

          {#if activeScope}
            <span class="inline-flex items-center gap-1 px-2 py-0.5 rounded-md bg-[var(--accent-soft)] border border-[var(--accent-border)] text-[var(--accent)] font-mono-meta text-[11px] shrink-0">
              <span>in:#{activeScope}</span>
              <button
                type="button"
                onclick={() => {
                  activeScope = null;
                  inputEl?.focus();
                }}
                class="hover:opacity-75 cursor-pointer"
                aria-label="Remove channel scope"
              >
                <Icon name="x" size={11} />
              </button>
            </span>
          {/if}

          <input
            bind:this={inputEl}
            bind:value={query}
            onkeydown={handleKeydown}
            placeholder={activeScope
              ? `Find in #${activeScope}... (notes, ext:xrns, after:7d, #tags)`
              : 'Find anything... (notes, ext:xrns, after:7d, date:2026-10, in:#channel)'}
            class="flex-1 min-w-0 bg-transparent outline-none text-[14px] text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)]"
          />

          {#if query}
            <button
              type="button"
              onclick={() => {
                query = '';
                inputEl?.focus();
              }}
              class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer"
              aria-label="Clear query"
            >
              <Icon name="x" size={13} />
            </button>
          {/if}

          <kbd class="font-mono-meta text-[10.5px] font-medium px-1.5 py-0.5 rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[var(--ink-muted)] shrink-0">
            Esc
          </kbd>
        </div>

        <div class="mt-2 flex items-center justify-between gap-2 flex-wrap">
          <div class="flex items-center flex-wrap gap-1">
            {#each quickChips as chip}
              <button
                type="button"
                onclick={() => appendChip(chip)}
                class="font-mono-meta text-[10.5px] px-1.5 py-0.5 rounded-sm bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer"
              >
                {chip}
              </button>
            {/each}
          </div>

          {#if onPinView && scopedQuery}
            {#if pinningView}
              <form onsubmit={submitPinView} class="inline-flex items-center gap-1">
                <input
                  bind:value={pinViewName}
                  placeholder="View name..."
                  class="px-2 py-0.5 rounded-sm bg-[var(--bg-canvas)] border border-[var(--accent-border)] text-[11px] text-[var(--ink-primary)] outline-none w-32"
                />
                <button
                  type="submit"
                  class="px-2 py-0.5 rounded-sm bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] text-[11px] font-medium cursor-pointer"
                >
                  Save
                </button>
                <button
                  type="button"
                  onclick={() => (pinningView = false)}
                  class="p-0.5 text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
                  aria-label="Cancel pin view"
                >
                  <Icon name="x" size={11} />
                </button>
              </form>
            {:else}
              <button
                type="button"
                onclick={() => {
                  pinViewName = query.trim().slice(0, 28);
                  pinningView = true;
                }}
                class="inline-flex items-center gap-1 px-2 py-0.5 rounded-sm bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] border border-[var(--border-hairline)] text-[11px] font-medium text-[var(--ink-primary)] transition cursor-pointer shrink-0"
                title="Save this search as a pinned view in the sidebar"
              >
                <Icon name="bookmark" size={11} />
                <span>Pin View</span>
              </button>
            {/if}
          {/if}
        </div>
      </div>

      <!-- Results list -->
      <div bind:this={listEl} class="overflow-y-auto flex-1 p-1.5 space-y-0.5">
        {#if matchingChannels.length > 0}
          <div class="px-2.5 py-1 text-[11px] font-medium text-[var(--ink-muted)]">Channels</div>
          {#each matchingChannels as ch, idx}
            <button
              type="button"
              data-qf-idx={idx}
              onmouseenter={() => (selectedIdx = idx)}
              onclick={() => {
                onSelectChannel(ch.slug);
                onClose();
              }}
              class={`w-full px-2.5 py-2 rounded-lg text-left text-[13px] flex items-center justify-between transition cursor-pointer ${
                selectedIdx === idx
                  ? 'bg-[var(--bg-selected)] text-[var(--ink-primary)] font-medium'
                  : 'text-[var(--ink-secondary)] hover:bg-[var(--bg-hover)]'
              }`}
            >
              <span class="flex items-center gap-2">
                <Icon name="hash" size={14} class="text-[var(--ink-muted)]" />
                <span>{ch.name}</span>
              </span>
              <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)]">Jump ↵</span>
            </button>
          {/each}
        {/if}

        {#if loading && displayedItems.length === 0}
          <div class="py-10 text-center text-xs text-[var(--ink-muted)]">Searching...</div>
        {:else if query.trim() && displayedItems.length === 0 && matchingChannels.length === 0}
          <div class="py-10 text-center text-xs text-[var(--ink-muted)]">
            No matches for "{query}"{activeScope ? ` in #${activeScope}` : ''}
          </div>
        {:else if displayedItems.length > 0}
          <div class="px-2.5 py-1 text-[11px] font-medium text-[var(--ink-muted)] flex items-center justify-between">
            <span>{query.trim() ? `Matches (${displayedItems.length})` : activeScope ? `Recent in #${activeScope}` : 'Recent items'}</span>
            {#if loading}<span class="font-mono-meta text-[10px]">updating...</span>{/if}
          </div>

          {#each displayedItems as it, rIdx (it.id)}
            {@const flatIdx = matchingChannels.length + rIdx}
            {@const isRowActive = selectedIdx === flatIdx}
            {@const firstAtt = it.attachments?.[0] ?? null}
            {@const thumbAtt = it.attachments?.find((a) => a.kind === 'image' || a.thumb_url) ?? null}
            {@const audioAtt = it.attachments?.find((a) => a.kind === 'audio') ?? null}
            {@const firstLink = it.links?.[0] ?? null}
            {@const labelParts = splitHighlight(primaryLabel(it), highlightPattern)}

            <!-- svelte-ignore a11y_no_static_element_interactions -->
            <div
              data-qf-idx={flatIdx}
              onmouseenter={() => {
                selectedIdx = flatIdx;
                if (inTauri && firstAtt) prewarmDragAttachments([firstAtt], { eager: true });
              }}
              class={`group/qf w-full px-2.5 py-2 rounded-lg flex items-center gap-2.5 transition ${
                isRowActive ? 'bg-[var(--bg-selected)]' : 'hover:bg-[var(--bg-hover)]'
              }`}
            >
              <!-- Main clickable jump zone -->
              <button
                type="button"
                onclick={() => {
                  onSelectItem(it);
                  onClose();
                }}
                class="flex-1 min-w-0 flex items-center gap-2.5 text-left cursor-pointer"
              >
                <!-- 36x36 visual preview tile -->
                {#if thumbAtt}
                  <img
                    src={resolveAssetUrl(thumbAtt.thumb_url || thumbAtt.content_url)}
                    alt=""
                    class="w-9 h-9 rounded-md object-cover shrink-0 border border-[var(--border-hairline)] bg-[var(--bg-subtle)]"
                  />
                {:else if firstAtt && (firstAtt.kind === 'file' || firstAtt.kind === 'document')}
                  <FileTypeIcon filename={firstAtt.filename} localPath={firstAtt.linked_path} size={36} />
                {:else}
                  <div class="w-9 h-9 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-secondary)] shrink-0">
                    <Icon
                      name={it.metadata?.kind === 'tab_dump'
                        ? 'app-window'
                        : audioAtt
                          ? 'music'
                          : firstAtt?.kind === 'video'
                            ? 'video'
                            : firstAtt
                              ? 'file-text'
                              : firstLink
                                ? 'link'
                                : 'layers'}
                      size={15}
                    />
                  </div>
                {/if}

                <div class="min-w-0 flex-1">
                  <div class="text-[13px] text-[var(--ink-primary)] truncate">
                    {#each labelParts as part}
                      {#if part.hit}
                        <mark class="qf-mark">{part.text}</mark>
                      {:else}
                        {part.text}
                      {/if}
                    {/each}
                  </div>
                  <div class="font-mono-meta text-[11px] text-[var(--ink-muted)] flex items-center gap-1.5 mt-0.5 truncate">
                    {#if it.channel_slug}
                      <span class="text-[var(--ink-secondary)]">#{it.channel_slug}</span>
                    {/if}
                    <span>· {formatRelativeDate(it.created_at)}</span>
                    {#if it.metadata?.kind === 'tab_dump'}
                      {@const tabTotal = typeof it.metadata.total_tabs === 'number' ? it.metadata.total_tabs : 0}
                      <span class="truncate">· Tab Dump{tabTotal > 0 ? ` (${tabTotal} tabs)` : ''}</span>
                    {:else if audioAtt}
                      <span class="truncate">
                        · {audioAtt.filename}{audioAtt.duration_ms ? ` (${formatDuration(audioAtt.duration_ms)})` : ''}
                      </span>
                    {:else if firstAtt}
                      <span class="truncate">
                        · {fileExtension(firstAtt.filename)} {formatBytes(firstAtt.size_bytes)}
                        {#if (it.attachments?.length ?? 0) > 1}
                          +{it.attachments!.length - 1}
                        {/if}
                      </span>
                    {:else if firstLink}
                      <span class="truncate">· {firstLink.domain}</span>
                    {/if}
                  </div>
                </div>
              </button>

              <!-- Direct row actions (Copy, Download, Drag-out) -->
              <div
                class={`flex items-center gap-0.5 shrink-0 transition ${
                  isRowActive ? 'opacity-100' : 'opacity-0 group-hover/qf:opacity-100'
                }`}
              >
                <button
                  type="button"
                  onclick={(e) => {
                    e.stopPropagation();
                    onCopyItem(it);
                  }}
                  class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-canvas)] transition cursor-pointer"
                  title={`Copy (${modLabel}C)`}
                  aria-label="Copy"
                >
                  <Icon name="copy" size={13} />
                </button>

                {#if firstAtt && !firstAtt.source_offline}
                  <button
                    type="button"
                    onclick={(e) => {
                      e.stopPropagation();
                      onDownloadAttachment(firstAtt);
                    }}
                    class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-canvas)] transition cursor-pointer"
                    title={`Download ${firstAtt.filename} (${modLabel}D)`}
                    aria-label="Download"
                  >
                    <Icon name="download" size={13} />
                  </button>

                  <div
                    role="button"
                    tabindex="0"
                    draggable={!inTauri}
                    onpointerdown={(e) => {
                      if (!inTauri) return;
                      e.stopPropagation();
                      beginNativePointerDrag(e, () => it.attachments ?? [firstAtt], {
                        onError: (msg) => onDragError?.(msg)
                      });
                    }}
                    ondragstart={(e) => !inTauri && setBrowserAttachmentDragData(e, firstAtt)}
                    class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-canvas)] cursor-grab active:cursor-grabbing transition"
                    title={inTauri ? 'Drag directly out into another app' : 'Drag file to export'}
                    aria-label="Drag attachment out"
                  >
                    <Icon name="grip" size={13} />
                  </div>
                {/if}
              </div>
            </div>
          {/each}
        {:else}
          <div class="py-10 text-center text-xs text-[var(--ink-muted)]">
            Type to find notes, filenames, links, OCR text, or #tags.
          </div>
        {/if}
      </div>

      <!-- Quiet keycap action legend -->
      <div class="h-8 px-3 border-t border-[var(--border-hairline)] bg-[var(--bg-frame)] flex items-center justify-between text-[11px] text-[var(--ink-muted)] font-mono-meta shrink-0">
        <div class="flex items-center gap-3">
          <span>↵ Jump</span>
          <span>{modLabel}C Copy</span>
          <span>{modLabel}D Save</span>
          <span class="hidden sm:inline">Grip to drag out</span>
        </div>
        <span>↑↓ Navigate</span>
      </div>
    </div>
  </div>
{/if}
