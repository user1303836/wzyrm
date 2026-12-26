<script lang="ts">
  import { onMount } from 'svelte';
  import {
    computeVirtualWindow,
    isExcludedByRule,
    isMessageIncluded,
    messageDomains,
    type PreviewMessage,
    type SelectionSpec
  } from '../../lib/discordImport';
  import { formatBytes } from '../../lib/format';
  import Icon from '../Icon.svelte';

  const ROW_HEIGHT = 60;

  let {
    items,
    selection,
    focusedIndex,
    inspectedId,
    hasMore,
    loading,
    partialScan = false,
    autoLoadMore = false,
    loadDisabled = false,
    hasError = false,
    quickFilterActive = false,
    hasActiveFilters = false,
    waitingReason = '',
    totalLabel = '',
    onSelectRow,
    onToggleRow,
    onLoadMore,
    onToggleAutoLoad,
    onClearQuickFilter,
    onResetFilters
  }: {
    items: PreviewMessage[];
    selection: SelectionSpec;
    focusedIndex: number;
    inspectedId: string | null;
    hasMore: boolean;
    loading: boolean;
    partialScan?: boolean;
    autoLoadMore?: boolean;
    loadDisabled?: boolean;
    hasError?: boolean;
    quickFilterActive?: boolean;
    hasActiveFilters?: boolean;
    waitingReason?: string;
    totalLabel?: string;
    onSelectRow: (index: number) => void;
    onToggleRow: (index: number, shiftKey: boolean) => void;
    onLoadMore: () => void;
    onToggleAutoLoad: (next: boolean) => void;
    onClearQuickFilter?: () => void;
    onResetFilters?: () => void;
  } = $props();

  let viewport = $state<HTMLDivElement>();
  let scrollTop = $state(0);
  let viewportHeight = $state(360);

  onMount(() => {
    if (!viewport) return;
    viewportHeight = viewport.clientHeight || 360;
    const ro = new ResizeObserver(() => {
      if (viewport) viewportHeight = viewport.clientHeight || 360;
    });
    ro.observe(viewport);
    return () => ro.disconnect();
  });

  const win = $derived(computeVirtualWindow(scrollTop, viewportHeight, items.length, ROW_HEIGHT, 6));
  const visibleSlice = $derived(items.slice(win.startIndex, win.endIndex));

  export function scrollToIndex(index: number) {
    if (!viewport) return;
    const rowTop = index * ROW_HEIGHT;
    const rowBottom = rowTop + ROW_HEIGHT;
    if (rowTop < viewport.scrollTop) {
      viewport.scrollTop = rowTop;
    } else if (rowBottom > viewport.scrollTop + viewport.clientHeight) {
      viewport.scrollTop = rowBottom - viewport.clientHeight;
    }
  }

  function handleScroll(e: Event) {
    const el = e.currentTarget as HTMLDivElement;
    scrollTop = el.scrollTop;
    if (autoLoadMore && hasMore && !loading && !loadDisabled) {
      const remaining = el.scrollHeight - el.scrollTop - el.clientHeight;
      if (remaining < ROW_HEIGHT * 4) {
        onLoadMore();
      }
    }
  }

  function formatCompactTimestamp(iso: string): string {
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return '';
    const datePart = d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
    const timePart = d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', hour12: false });
    return `${datePart} · ${timePart}`;
  }

  function attachmentBadges(msg: PreviewMessage): string[] {
    const atts = msg.attachments ?? [];
    if (atts.length === 0) return [];
    let imgs = 0;
    let vids = 0;
    let auds = 0;
    let audioBytes = 0;
    let others = 0;
    for (const a of atts) {
      const k = (a.kind || a.mime_type || a.content_type || '').toLowerCase();
      if (k.startsWith('image')) imgs++;
      else if (k.startsWith('video')) vids++;
      else if (k.startsWith('audio')) {
        auds++;
        audioBytes += a.size_bytes ?? 0;
      } else {
        others++;
      }
    }
    const out: string[] = [];
    if (imgs > 0) out.push(imgs === 1 ? 'img' : `img x${imgs}`);
    if (vids > 0) out.push(vids === 1 ? 'video' : `video x${vids}`);
    if (auds > 0) out.push(audioBytes > 0 ? `audio · ${formatBytes(audioBytes)}` : auds === 1 ? 'audio' : `audio x${auds}`);
    if (others > 0) out.push(others === 1 ? 'file' : `files x${others}`);
    return out;
  }

  function rowExcerpt(msg: PreviewMessage): string {
    const text = (msg.excerpt || msg.content || '').replace(/\s+/g, ' ').trim();
    if (text) return text;
    if (msg.poll?.question) return `Poll: ${msg.poll.question}`;
    if (msg.embeds?.[0]?.title) return msg.embeds[0].title;
    if (msg.embeds?.[0]?.description) return msg.embeds[0].description;
    if (msg.attachments?.length) return msg.attachments.map((a) => a.filename).join(', ');
    if (msg.stickers?.length) return msg.stickers.map((s) => `Sticker: ${s.name}`).join(', ');
    return '(empty message)';
  }
</script>

<div class="flex flex-col h-full min-h-0">
  <div
    bind:this={viewport}
    onscroll={handleScroll}
    role="listbox"
    aria-label="Preview messages"
    class="flex-1 overflow-y-auto min-h-0"
  >
    {#if items.length === 0 && !loading}
      <div class="h-full flex flex-col items-center justify-center text-center px-6 py-10 space-y-1.5">
        {#if waitingReason}
          <Icon name="clock" size={20} class="text-[var(--ink-faint)]" />
          <div class="text-[13px] font-medium text-[var(--ink-primary)]">{waitingReason}</div>
          <p class="text-[11.5px] text-[var(--ink-muted)] max-w-[320px]">
            Preview results will appear automatically as soon as Discord responds.
          </p>
        {:else if hasError}
          <Icon name="alert-circle" size={20} class="text-[var(--status-danger)]" />
          <div class="text-[13px] font-medium text-[var(--ink-primary)]">Could not load preview</div>
          <p class="text-[11.5px] text-[var(--ink-muted)] max-w-[320px]">
            Check the error banner above and try again.
          </p>
        {:else if quickFilterActive}
          <Icon name="search" size={20} class="text-[var(--ink-faint)]" />
          <div class="text-[13px] font-medium text-[var(--ink-primary)]">No loaded messages match that filter</div>
          <p class="text-[11.5px] text-[var(--ink-muted)] max-w-[320px]">
            Clear the quick search box to see all loaded preview messages.
          </p>
          {#if onClearQuickFilter}
            <button
              type="button"
              onclick={onClearQuickFilter}
              class="mt-1 min-h-7 px-3 py-1 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] font-medium text-[var(--ink-primary)] transition-colors duration-100 cursor-pointer"
            >
              Clear search
            </button>
          {/if}
        {:else}
          <Icon name="inbox" size={20} class="text-[var(--ink-faint)]" />
          <div class="text-[13px] font-medium text-[var(--ink-primary)]">No matching messages</div>
          <p class="text-[11.5px] text-[var(--ink-muted)] max-w-[320px]">
            {partialScan
              ? 'Nothing matched in the scanned window yet. Click Continue scanning below to check older history.'
              : 'Try broadening your date range, keywords, or selected channels.'}
          </p>
          {#if hasActiveFilters && onResetFilters}
            <button
              type="button"
              onclick={onResetFilters}
              class="mt-1 min-h-7 px-3 py-1 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] font-medium text-[var(--ink-primary)] transition-colors duration-100 cursor-pointer"
            >
              Reset filters
            </button>
          {/if}
        {/if}
      </div>
    {:else}
      <div class="relative w-full" style={`height: ${win.totalHeight}px;`}>
        <div class="absolute inset-x-0 top-0" style={`transform: translateY(${win.offsetTop}px);`}>
          {#each visibleSlice as msg, localIdx (msg.id)}
            {@const idx = win.startIndex + localIdx}
            {@const included = isMessageIncluded(msg, selection)}
            {@const rule = isExcludedByRule(msg, selection)}
            {@const isFocused = idx === focusedIndex}
            {@const isInspected = msg.id === inspectedId}
            {@const badges = attachmentBadges(msg)}
            {@const doms = messageDomains(msg)}
            <div
              role="option"
              aria-selected={isInspected}
              tabindex={isFocused ? 0 : -1}
              data-preview-row={idx}
              onclick={() => onSelectRow(idx)}
              onkeydown={(e) => {
                if (e.key === 'Enter') onSelectRow(idx);
              }}
              class={`h-[60px] px-3 border-b border-[var(--border-hairline)] flex items-start gap-2.5 py-2 cursor-pointer transition-colors duration-100 select-none ${
                isFocused
                  ? 'bg-[var(--bg-selected)]'
                  : isInspected
                    ? 'bg-[var(--bg-hover)]/75'
                    : !included
                      ? 'bg-[var(--bg-subtle)]/45 hover:bg-[var(--bg-hover)]/60'
                      : 'hover:bg-[var(--bg-hover)]/50'
              }`}
            >
              <!-- Selection checkbox -->
              <button
                type="button"
                role="checkbox"
                aria-checked={included ? 'true' : 'false'}
                aria-label={included ? `Exclude message from ${msg.author_name}` : `Include message from ${msg.author_name}`}
                disabled={Boolean(rule)}
                onclick={(e) => {
                  e.stopPropagation();
                  onToggleRow(idx, e.shiftKey);
                }}
                class={`mt-0.5 w-4 h-4 rounded-xs border flex items-center justify-center shrink-0 transition-colors duration-100 ${
                  rule
                    ? 'bg-[var(--bg-subtle)] border-[var(--border-subtle)] cursor-not-allowed'
                    : included
                      ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)] cursor-pointer'
                      : 'bg-[var(--bg-canvas)] border-[var(--border-strong)] hover:border-[var(--ink-muted)] cursor-pointer'
                }`}
              >
                {#if included}
                  <Icon name="check" size={11} strokeWidth={2.4} />
                {/if}
              </button>

              <!-- Message summary -->
              <div class="min-w-0 flex-1 space-y-0.5">
                <div class="flex items-center justify-between gap-2 min-w-0">
                  <div class="flex items-center gap-1.5 min-w-0">
                    <span class={`text-[12px] font-medium truncate ${included ? 'text-[var(--ink-primary)]' : 'text-[var(--ink-secondary)] line-through decoration-[var(--ink-muted)]'}`}>
                      {msg.author_name}
                    </span>
                    {#if msg.author_is_bot}
                      <span class="px-1 py-px rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] font-mono-meta text-[9px] uppercase text-[var(--ink-muted)] shrink-0">
                        bot
                      </span>
                    {/if}
                    {#if msg.channel_name}
                      <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">
                        #{msg.channel_name}
                      </span>
                    {/if}
                    {#if rule}
                      <span class="px-1.5 py-px rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-muted)] text-[10px] shrink-0">
                        excluded by rule
                      </span>
                    {:else if msg.already_imported}
                      <span class="px-1.5 py-px rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-muted)] font-mono-meta text-[10px] shrink-0">
                        imported
                      </span>
                    {/if}
                  </div>
                  <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] tabular-nums shrink-0">
                    {formatCompactTimestamp(msg.timestamp)}
                  </span>
                </div>

                <div class="flex items-center justify-between gap-2 min-w-0">
                  <span class={`text-[12px] truncate ${included ? 'text-[var(--ink-secondary)]' : 'text-[var(--ink-muted)] line-through decoration-[var(--ink-muted)]'}`}>
                    {rowExcerpt(msg)}
                  </span>
                  {#if badges.length > 0 || doms.length > 0 || msg.pinned}
                    <div class="flex items-center gap-1 shrink-0">
                      {#if msg.pinned}
                        <span class="px-1 py-px rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-muted)] font-mono-meta text-[10px]">
                          pin
                        </span>
                      {/if}
                      {#each badges.slice(0, 2) as badge}
                        <span class="px-1.5 py-px rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-secondary)] font-mono-meta text-[10px]">
                          {badge}
                        </span>
                      {/each}
                      {#if badges.length === 0 && doms.length > 0}
                        <span class="px-1.5 py-px rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-secondary)] font-mono-meta text-[10px] max-w-[120px] truncate">
                          {doms[0]}
                        </span>
                      {/if}
                    </div>
                  {/if}
                </div>
              </div>
            </div>
          {/each}
        </div>
      </div>
    {/if}
  </div>

  <!-- Pagination Footer -->
  <div class="px-3 py-2 border-t border-[var(--border-hairline)] bg-[var(--bg-subtle)]/35 flex items-center justify-between gap-3 shrink-0">
    <div class="flex items-center gap-2 min-w-0">
      {#if hasMore || partialScan}
        <button
          type="button"
          disabled={loading || loadDisabled}
          onclick={onLoadMore}
          class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] font-medium text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer disabled:opacity-50"
        >
          {#if loading}
            <svg class="w-3 h-3 wzyrm-spin shrink-0" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.25" stroke-width="1.6" />
              <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
            </svg>
            <span>{partialScan ? 'Scanning…' : 'Loading…'}</span>
          {:else}
            <span>
              {partialScan
                ? 'Continue scanning'
                : totalLabel
                  ? `Load more (25) — ${items.length.toLocaleString()} of ${totalLabel}`
                  : 'Load more (25)'}
            </span>
          {/if}
        </button>
      {:else if items.length > 0}
        <span class="font-mono-meta text-[11px] text-[var(--ink-muted)] tabular-nums">
          All {items.length.toLocaleString()} loaded
        </span>
      {:else if loading}
        <span class="text-[11px] text-[var(--ink-muted)]">Loading preview…</span>
      {/if}
    </div>

    {#if hasMore || partialScan}
      <label class="inline-flex items-center gap-1.5 text-[11px] text-[var(--ink-muted)] cursor-pointer shrink-0">
        <input
          type="checkbox"
          checked={autoLoadMore}
          onchange={(e) => onToggleAutoLoad((e.currentTarget as HTMLInputElement).checked)}
          class="accent-[var(--accent)] cursor-pointer"
        />
        <span>Auto-load</span>
      </label>
    {/if}
  </div>
</div>
