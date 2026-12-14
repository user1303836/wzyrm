<script lang="ts">
  import ExpiryBadge from './ExpiryBadge.svelte';
  import type { Item } from '../lib/types';
  import { channelLabel } from '../lib/channels';
  import { formatTimeExact, formatTimeShort } from '../lib/format';
  import { fetchTabDump } from '../lib/api';
  import { openUrlsInNewBrowserWindow } from '../lib/native';
  import Icon from './Icon.svelte';

  let {
    item,
    showChannelBadge = false,
    highlighted = false,
    focused = false,
    onOpen,
    onFocusItem,
    onJumpChannel,
    onTogglePin,
    onKeep,
    onContextMenu,
    onToast
  }: {
    item: Item;
    showChannelBadge?: boolean;
    highlighted?: boolean;
    focused?: boolean;
    onOpen: (item: Item) => void;
    onFocusItem?: (item: Item) => void;
    onJumpChannel: (slug: string) => void;
    onTogglePin: (item: Item) => void;
    onKeep: (item: Item) => void;
    onContextMenu?: (e: MouseEvent, item: Item) => void;
    onToast?: (msg: string) => void;
  } = $props();

  let openingWindow = $state(false);

  const meta = $derived((item.metadata ?? {}) as Record<string, unknown>);
  const totalTabs = $derived(typeof meta.total_tabs === 'number' ? meta.total_tabs : 0);
  const unfiledTabs = $derived(
    typeof item.reply_count === 'number'
      ? item.reply_count
      : item.reply_thread_id
        ? 0
        : totalTabs
  );
  const domainsCount = $derived(typeof meta.domains_count === 'number' ? meta.domains_count : 0);
  const browserName = $derived(typeof meta.browser === 'string' ? meta.browser : '');
  const title = $derived(item.body?.trim() || `${String(meta.created_label || '')} Tab Dump`.trim());

  const tabCountLabel = $derived.by(() => {
    if (totalTabs > 0 && unfiledTabs !== totalTabs) {
      return `${unfiledTabs} of ${totalTabs} tabs`;
    }
    const n = unfiledTabs || totalTabs;
    return `${n} ${n === 1 ? 'tab' : 'tabs'}`;
  });

  const recentlyCreated = $derived.by(() => {
    const t = Date.parse(item.created_at);
    return Number.isFinite(t) && Date.now() - t < 15000;
  });

  async function handleQuickOpenWindow(e: MouseEvent) {
    e.stopPropagation();
    if (openingWindow) return;
    openingWindow = true;
    try {
      const detail = await fetchTabDump(item.id);
      const urls = detail.tabs
        .map((t) => t.links?.[0]?.canonical_url || t.links?.[0]?.url || (typeof t.metadata?.tab_url === 'string' ? t.metadata.tab_url : t.body))
        .filter((u): u is string => Boolean(u && /^https?:\/\//i.test(u)));
      if (urls.length === 0) {
        onToast?.('No remaining tabs to open');
        return;
      }
      const opened = await openUrlsInNewBrowserWindow(urls);
      onToast?.(`Opened ${opened} ${opened === 1 ? 'tab' : 'tabs'} in a new browser window`);
    } catch (err) {
      onToast?.(err instanceof Error ? err.message : 'Failed to open tabs');
    } finally {
      openingWindow = false;
    }
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<article
  data-wzyrm-part="card"
  data-item-id={item.id}
  tabindex="-1"
  onkeydown={e => {
    if (e.target === e.currentTarget && e.key === 'Enter') onOpen(item);
  }}
  oncontextmenu={(e) => onContextMenu?.(e, item)}
  onclick={() => {
    onFocusItem?.(item);
    onOpen(item);
  }}
  class={`group relative rounded-lg border px-3 py-2.5 transition-colors cursor-pointer ${
    highlighted ? 'item-jump-highlight' : ''
  } ${
    focused
      ? 'border-[var(--accent-border)] bg-[var(--bg-subtle)]/85'
      : item.pinned
        ? "pl-3.5 border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 hover:border-[var(--border-strong)] before:content-[''] before:absolute before:left-0 before:top-2 before:bottom-2 before:w-[2px] before:rounded-full before:bg-[var(--accent)]"
        : 'border-[var(--border-subtle)] bg-[var(--bg-subtle)]/50 hover:border-[var(--border-strong)] hover:bg-[var(--bg-subtle)]/80'
  }`}
>
  <div class="flex items-center justify-between gap-3">
    <div class="flex items-center gap-2.5 min-w-0 flex-1">
      <div class="w-8 h-8 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-secondary)] shrink-0">
        <Icon name="app-window" size={15} />
      </div>

      <div class="min-w-0 flex-1">
        <div class="flex items-center gap-2 min-w-0">
          <span class="text-[13px] font-medium text-[var(--ink-primary)] truncate">{title}</span>
          {#if recentlyCreated && unfiledTabs > 0}
            <span class="inline-flex items-center gap-1 font-mono-meta text-[10px] px-1.5 py-0.5 rounded-sm bg-[var(--bg-canvas)] border border-[var(--border-hairline)] text-[var(--ink-muted)] shrink-0">
              <svg class="w-2.5 h-2.5 wzyrm-spin" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.22" stroke-width="1.5" />
                <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
              </svg>
              <span>Archiving…</span>
            </span>
          {/if}
        </div>

        <div class="mt-0.5 flex items-center flex-wrap gap-1.5 font-mono-meta text-[11px] text-[var(--ink-muted)]">
          <span class="tabular-nums text-[var(--ink-secondary)]">{tabCountLabel}</span>
          {#if domainsCount > 0}
            <span>·</span>
            <span class="tabular-nums">{domainsCount} {domainsCount === 1 ? 'domain' : 'domains'}</span>
          {/if}
          {#if browserName}
            <span>·</span>
            <span>{browserName}</span>
          {/if}
          {#if showChannelBadge && item.channel_slug}
            <span>·</span>
            <button
              type="button"
              onclick={(e) => {
                e.stopPropagation();
                onJumpChannel(item.channel_slug!);
              }}
              class="hover:text-[var(--ink-primary)] cursor-pointer"
            >
              {channelLabel(item.channel_slug)}
            </button>
          {/if}
          <span>·</span>
          <time datetime={item.created_at} title={formatTimeExact(item.created_at)}>{formatTimeShort(item.created_at)}</time>
          {#if item.expires_at}<ExpiryBadge {item} {onKeep} />{/if}
        </div>
      </div>
    </div>

    <div class="flex items-center gap-1 shrink-0">
      <div class="dump-actions opacity-0 group-hover:opacity-100 focus-within:opacity-100 flex items-center gap-0.5 transition">
        <button
          type="button"
          onclick={handleQuickOpenWindow}
          disabled={openingWindow}
          class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer disabled:opacity-40"
          title="Open remaining tabs in a new browser window"
          aria-label="Open tabs in a new browser window"
        >
          <Icon name="external-link" size={13} />
        </button>
        <button
          type="button"
          onclick={(e) => {
            e.stopPropagation();
            onTogglePin(item);
          }}
          class={`p-1.5 rounded-md hover:bg-[var(--bg-hover)] transition cursor-pointer ${
            item.pinned ? 'text-[var(--accent)]' : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
          }`}
          title={item.pinned ? 'Unpin' : 'Pin'}
          aria-label={item.pinned ? 'Unpin tab dump' : 'Pin tab dump'}
        >
          <Icon name={item.pinned ? 'pin-filled' : 'pin'} size={13} />
        </button>
        <button
          type="button"
          onclick={(e) => {
            e.stopPropagation();
            onContextMenu?.(e, item);
          }}
          class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer"
          data-tip aria-label="More" aria-haspopup="menu"
        >
          <Icon name="more" size={14} />
        </button>
      </div>

      <button
        type="button"
        onclick={(e) => {
          e.stopPropagation();
          onOpen(item);
        }}
        class="h-7 px-2.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[11.5px] font-medium text-[var(--ink-primary)] inline-flex items-center gap-1 transition cursor-pointer"
      >
        <span>Open</span>
        <Icon name="arrow-right" size={12} />
      </button>
    </div>
  </div>
</article>

<style>
  @media (hover: none), (width < 48rem) {
    .dump-actions { opacity: 1; }
    .dump-actions button:not([aria-haspopup]) { display: none; }
  }
</style>
