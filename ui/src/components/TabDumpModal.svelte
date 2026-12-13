<script lang="ts">
  import type { Channel, Item } from '../lib/types';
  import { createTabDump } from '../lib/api';
  import { closeBrowserWindow, detectBrowserTabs, type BrowserWindowTabs } from '../lib/native';
  import Icon from './Icon.svelte';

  let {
    open,
    channels,
    defaultChannelSlug,
    onClose,
    onCreated,
    onToast
  }: {
    open: boolean;
    channels: Channel[];
    defaultChannelSlug: string;
    onClose: () => void;
    onCreated: (item: Item, tabCount: number) => void;
    onToast?: (msg: string) => void;
  } = $props();

  let loading = $state(false);
  let submitting = $state<'close' | 'keep' | null>(null);
  let errorMsg = $state<string | null>(null);
  let windows = $state<BrowserWindowTabs[]>([]);
  let selectedIdx = $state(0);
  let targetSlug = $state('_');
  let keepPinned = $state(true);

  const selectedWindow = $derived(windows[selectedIdx] ?? null);

  const tabsToDump = $derived.by(() => {
    if (!selectedWindow) return [];
    return keepPinned ? selectedWindow.tabs.filter((t) => !t.pinned) : selectedWindow.tabs;
  });

  const pinnedCount = $derived.by(() => {
    if (!selectedWindow) return 0;
    return selectedWindow.tabs.filter((t) => t.pinned).length;
  });

  const uniqueDomainsCount = $derived.by(() => {
    const set = new Set<string>();
    for (const t of tabsToDump) {
      try {
        set.add(new URL(t.url).hostname.replace(/^www\./, '').toLowerCase());
      } catch {}
    }
    return set.size;
  });

  async function scan() {
    loading = true;
    errorMsg = null;
    try {
      const detected = await detectBrowserTabs();
      windows = detected.filter((w) => w.tabs.length > 0);
      selectedIdx = 0;
    } catch (err) {
      windows = [];
      errorMsg = err instanceof Error ? err.message : 'Unable to read open browser tabs';
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    if (open) {
      targetSlug = defaultChannelSlug || channels[0]?.slug || '_';
      keepPinned = true;
      submitting = null;
      scan();
    }
  });

  async function executeDump(closeAfter: boolean) {
    if (!selectedWindow || tabsToDump.length === 0 || submitting) return;
    submitting = closeAfter ? 'close' : 'keep';
    errorMsg = null;

    try {
      const res = await createTabDump(targetSlug, {
        browser: selectedWindow.browser,
        tabs: tabsToDump.map((t) => ({
          url: t.url,
          title: t.title || undefined,
          pinned: t.pinned
        }))
      });

      // Only close browser tabs after POST /tab-dumps returns 201 Created.
      if (closeAfter) {
        try {
          await closeBrowserWindow(
            selectedWindow.browser,
            tabsToDump.map((t) => t.url),
            keepPinned
          );
        } catch (closeErr) {
          const msg = closeErr instanceof Error ? closeErr.message : 'could not close browser window';
          onToast?.(`Saved ${res.tab_count} tabs, but ${msg}`);
        }
      }

      onCreated(res.item, res.tab_count);
      onClose();
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : 'Failed to save tab dump';
    } finally {
      submitting = null;
    }
  }

  function handleKeydown(e: KeyboardEvent) {
    if (!open) return;
    if (e.key === 'Escape' && !submitting) {
      e.preventDefault();
      onClose();
    }
  }
</script>

<svelte:window onkeydown={handleKeydown} />

{#if open}
  <div
    class="fixed inset-0 z-50 bg-[var(--bg-overlay)] flex items-center justify-center p-4"
    role="dialog"
    aria-modal="true"
    aria-label="Dump browser tabs"
  >
    <button
      type="button"
      aria-label="Close"
      onclick={() => !submitting && onClose()}
      class="fixed inset-0 cursor-default"
    ></button>

    <div
      data-wzyrm-part="modal"
      class="relative z-10 w-full max-w-[500px] rounded-xl bg-[var(--bg-elevated)] border border-[var(--border-subtle)] overflow-hidden flex flex-col max-h-[84vh] animate-item-in"
      style="box-shadow: var(--shadow-popover);"
    >
      <div class="h-12 px-4 border-b border-[var(--border-hairline)] flex items-center justify-between gap-2 shrink-0">
        <div class="flex items-center gap-2 min-w-0">
          <Icon name="app-window" size={15} class="text-[var(--ink-secondary)]" />
          <span class="text-[14px] font-semibold tracking-[-0.015em] text-[var(--ink-primary)]">
            Dump Browser Tabs
          </span>
        </div>
        <div class="flex items-center gap-1">
          <button
            type="button"
            onclick={scan}
            disabled={loading || Boolean(submitting)}
            class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer disabled:opacity-40"
            title="Rescan open browsers"
            aria-label="Rescan open browsers"
          >
            <Icon name="refresh" size={13} />
          </button>
          <button
            type="button"
            onclick={() => !submitting && onClose()}
            class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
            aria-label="Close modal"
          >
            <Icon name="x" size={15} />
          </button>
        </div>
      </div>

      <div class="p-4 overflow-y-auto flex-1 space-y-4 text-xs">
        {#if loading}
          <div class="py-10 flex flex-col items-center justify-center gap-2.5 text-[var(--ink-muted)]">
            <svg class="w-4 h-4 wzyrm-spin" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.22" stroke-width="1.5" />
              <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
            </svg>
            <span class="font-mono-meta text-[11.5px]">Scanning open browser windows…</span>
          </div>
        {:else if errorMsg}
          <div class="rounded-lg border border-[var(--status-danger)]/35 bg-[var(--status-danger-soft)] p-3.5 space-y-2">
            <div class="flex items-start gap-2 text-[var(--status-danger)]">
              <Icon name="alert-circle" size={15} class="mt-0.5" />
              <div class="leading-relaxed whitespace-pre-wrap">{errorMsg}</div>
            </div>
            <div class="pt-1">
              <button
                type="button"
                onclick={scan}
                class="px-2.5 py-1 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[11.5px] font-medium text-[var(--ink-primary)] transition cursor-pointer"
              >
                Try Again
              </button>
            </div>
          </div>
        {:else if windows.length === 0}
          <div class="py-8 text-center space-y-2">
            <div class="text-[13px] font-medium text-[var(--ink-primary)]">No dumpable browser tabs found</div>
            <p class="text-[11.5px] text-[var(--ink-muted)] max-w-xs mx-auto leading-relaxed">
              Open a window in Safari, Chrome, Brave, Arc, Edge, Vivaldi, or Dia — or use the wzyrm browser extension.
            </p>
          </div>
        {:else}
          {#if windows.length > 1}
            <div class="space-y-1.5">
              <div class="text-[11px] font-medium text-[var(--ink-secondary)]">Browser Window</div>
              <div class="grid grid-cols-1 gap-1.5">
                {#each windows as win, idx (win.browser + idx)}
                  <button
                    type="button"
                    onclick={() => (selectedIdx = idx)}
                    class={`px-3 py-2 rounded-lg border text-left flex items-center justify-between gap-2 transition cursor-pointer ${
                      idx === selectedIdx
                        ? 'border-[var(--accent)] bg-[var(--accent-soft)]/55 text-[var(--ink-primary)]'
                        : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:border-[var(--border-strong)] text-[var(--ink-secondary)]'
                    }`}
                  >
                    <div class="min-w-0">
                      <div class="text-[12.5px] font-medium text-[var(--ink-primary)] truncate">{win.browser}</div>
                      {#if win.window_title}
                        <div class="text-[11px] text-[var(--ink-muted)] truncate">{win.window_title}</div>
                      {/if}
                    </div>
                    <span class="font-mono-meta text-[11px] px-1.5 py-0.5 rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-secondary)] shrink-0 tabular-nums">
                      {win.tabs.length} {win.tabs.length === 1 ? 'tab' : 'tabs'}
                    </span>
                  </button>
                {/each}
              </div>
            </div>
          {:else if selectedWindow}
            <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/60 px-3 py-2.5 flex items-center justify-between gap-2">
              <div class="min-w-0">
                <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">{selectedWindow.browser}</div>
                {#if selectedWindow.window_title}
                  <div class="text-[11px] text-[var(--ink-muted)] truncate">{selectedWindow.window_title}</div>
                {/if}
              </div>
              <span class="font-mono-meta text-[11px] text-[var(--ink-secondary)] shrink-0 tabular-nums">
                {tabsToDump.length} {tabsToDump.length === 1 ? 'tab' : 'tabs'} · {uniqueDomainsCount} {uniqueDomainsCount === 1 ? 'domain' : 'domains'}
              </span>
            </div>
          {/if}

          <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
            <label class="flex flex-col gap-1">
              <span class="text-[11px] font-medium text-[var(--ink-secondary)]">Destination channel</span>
              <select
                bind:value={targetSlug}
                class="h-8 px-2.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-[12px] font-mono-meta text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)]"
              >
                {#each channels as ch (ch.id)}
                  <option value={ch.slug}>#{ch.slug}</option>
                {/each}
              </select>
            </label>

            <div class="flex flex-col justify-end">
              <label class="h-8 px-2.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] flex items-center justify-between gap-2 cursor-pointer">
                <span class="text-[12px] text-[var(--ink-primary)]">Keep pinned tabs open</span>
                <input
                  type="checkbox"
                  bind:checked={keepPinned}
                  class="accent-[var(--accent)] w-3.5 h-3.5 cursor-pointer"
                />
              </label>
            </div>
          </div>

          {#if pinnedCount > 0}
            <p class="text-[11px] font-mono-meta text-[var(--ink-muted)]">
              {keepPinned
                ? `${pinnedCount} pinned ${pinnedCount === 1 ? 'tab' : 'tabs'} excluded and will stay open.`
                : `Including ${pinnedCount} pinned ${pinnedCount === 1 ? 'tab' : 'tabs'}.`}
            </p>
          {/if}

          <div class="rounded-lg border border-[var(--border-hairline)] bg-[var(--bg-canvas)] max-h-[190px] overflow-y-auto divide-y divide-[var(--border-hairline)]">
            {#if tabsToDump.length === 0}
              <div class="px-3 py-4 text-center text-[11.5px] text-[var(--ink-muted)]">
                All tabs in this window are pinned. Uncheck "Keep pinned tabs open" to dump them.
              </div>
            {:else}
              {#each tabsToDump as t, idx (t.url + idx)}
                <div class="px-2.5 py-1.5 flex items-center justify-between gap-2 min-w-0">
                  <div class="min-w-0 flex-1">
                    <div class="text-[11.5px] text-[var(--ink-primary)] truncate">{t.title || t.url}</div>
                    <div class="font-mono-meta text-[10px] text-[var(--ink-muted)] truncate">{t.url}</div>
                  </div>
                  {#if t.pinned}
                    <Icon name="pin" size={11} class="text-[var(--ink-muted)]" />
                  {/if}
                </div>
              {/each}
            {/if}
          </div>

          <p class="text-[11px] text-[var(--ink-muted)] leading-relaxed">
            Saves as a single collapsed Tab Dump card in <span class="font-mono-meta text-[var(--ink-secondary)]">#{targetSlug}</span>.
            Browser tabs are only closed after wzyrm confirms the dump is written to disk.
          </p>
        {/if}
      </div>

      {#if !loading && windows.length > 0 && selectedWindow}
        <div class="px-4 py-3 border-t border-[var(--border-hairline)] bg-[var(--bg-frame)] flex items-center justify-end gap-2 shrink-0">
          <button
            type="button"
            disabled={tabsToDump.length === 0 || Boolean(submitting)}
            onclick={() => executeDump(false)}
            class="h-8 px-3 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[12px] font-medium text-[var(--ink-primary)] transition cursor-pointer disabled:opacity-40"
          >
            {submitting === 'keep' ? 'Dumping…' : 'Dump (Keep Open)'}
          </button>
          <button
            type="button"
            disabled={tabsToDump.length === 0 || Boolean(submitting)}
            onclick={() => executeDump(true)}
            class="h-8 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[12px] font-medium transition cursor-pointer disabled:opacity-40"
          >
            {submitting === 'close' ? 'Saving & Closing…' : `Dump & Close Window (${tabsToDump.length})`}
          </button>
        </div>
      {/if}
    </div>
  </div>
{/if}
