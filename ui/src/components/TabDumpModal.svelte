<script lang="ts">
  import { channelIndex, channelLabel } from '../lib/channels';
  import { autofocus, escape, focusPanel, overlayDrag } from '../lib/focus';
  import { untrack } from 'svelte';
  import type { Channel, ChannelRedirects, Item } from '../lib/types';
  import { normalizeTabUrl } from '../lib/tabResume';
  import { createTabDump } from '../lib/api';
  import {
    closeBrowserWindow,
    detectBrowserTabs,
    isTauriMacOS,
    type BrowserWindowTabs,
    type DetectedTab
  } from '../lib/native';
  import Icon from './Icon.svelte';

  let {
    open,
    channels,
    channelRedirects,
    defaultChannelId,
    onClose,
    onCreated,
    onToast
  }: {
    open: boolean;
    channels: Channel[];
    channelRedirects?: ChannelRedirects;
    defaultChannelId?: string;
    onClose: () => void;
    onCreated: (item: Item, tabCount: number) => void;
    onToast?: (msg: string) => void;
  } = $props();

  let loading = $state(false);
  let submitting = $state<'close' | 'keep' | null>(null);
  let errorMsg = $state<string | null>(null);
  let windows = $state<BrowserWindowTabs[]>([]);
  let selectedKeys = $state<Set<string>>(new Set());
  let targetId = $state('');
  const target = $derived(channels.find((ch) => ch.id === targetId));
  let keepPinned = $state(true);

  $effect(() => {
    if (!open || !targetId || target) return;
    const remapped = channelIndex(channels, [], channelRedirects).resolve(targetId);
    if (remapped) targetId = remapped.id;
    else if (defaultChannelId && channels.some((ch) => ch.id === defaultChannelId)) targetId = defaultChannelId;
  });

  function windowKey(w: BrowserWindowTabs, idx: number): string {
    return `${w.browser}::${w.window_id || idx}`;
  }

  function domainOf(url: string): string {
    try {
      return new URL(url).hostname.replace(/^www\./, '').toLowerCase();
    } catch {
      return '';
    }
  }

  function domainCountFor(list: DetectedTab[]): number {
    const set = new Set<string>();
    for (const t of list) {
      const d = domainOf(t.url);
      if (d) set.add(d);
    }
    return set.size;
  }

  function windowDumpableTabs(w: BrowserWindowTabs): DetectedTab[] {
    return w.tabs.filter(t => (!keepPinned || !t.pinned) && normalizeTabUrl(t.url));
  }

  function dedupeTabs(winList: BrowserWindowTabs[], excludePinned: boolean): DetectedTab[] {
    const seen = new Set<string>();
    const out: DetectedTab[] = [];
    for (const w of winList) {
      for (const t of w.tabs) {
        if (excludePinned && t.pinned) continue;
        const norm = normalizeTabUrl(t.url);
        if (!norm || seen.has(norm)) continue;
        seen.add(norm);
        out.push(t);
      }
    }
    return out;
  }

  const selectedWindows = $derived(
    windows.filter((w, idx) => selectedKeys.has(windowKey(w, idx)))
  );

  const allSelected = $derived(
    windows.length > 0 && selectedWindows.length === windows.length
  );

  const onlyActiveSelected = $derived(
    windows.length > 0 &&
      selectedWindows.length === 1 &&
      selectedKeys.has(windowKey(windows[0], 0))
  );

  const allDumpableCount = $derived(dedupeTabs(windows, keepPinned).length);

  const tabsToDump = $derived(dedupeTabs(selectedWindows, keepPinned));

  const pinnedCount = $derived.by(() => {
    const seen = new Set<string>();
    let count = 0;
    for (const w of selectedWindows) {
      for (const t of w.tabs) {
        if (!t.pinned) continue;
        const norm = normalizeTabUrl(t.url);
        if (!norm || seen.has(norm)) continue;
        seen.add(norm);
        count++;
      }
    }
    return count;
  });

  const uniqueDomainsCount = $derived(domainCountFor(tabsToDump));

  const closeCtaLabel = $derived.by(() => {
    if (submitting === 'close') return 'Saving & Closing…';
    if (selectedWindows.length > 1) {
      return `Dump & Close ${selectedWindows.length} Windows (${tabsToDump.length})`;
    }
    return `Dump & Close Window (${tabsToDump.length})`;
  });

  function toggleWindow(w: BrowserWindowTabs, idx: number) {
    const key = windowKey(w, idx);
    const next = new Set(selectedKeys);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    selectedKeys = next;
  }

  function selectAllWindows() {
    selectedKeys = new Set(windows.map((w, idx) => windowKey(w, idx)));
  }

  function selectActiveOnly() {
    if (windows.length === 0) {
      selectedKeys = new Set();
      return;
    }
    selectedKeys = new Set([windowKey(windows[0], 0)]);
  }

  async function scan() {
    loading = true;
    errorMsg = null;
    try {
      const detected = await detectBrowserTabs();
      const nonEmpty = detected.filter((w) => w.tabs.length > 0);
      windows = nonEmpty;
      selectedKeys = nonEmpty.length > 0 ? new Set([windowKey(nonEmpty[0], 0)]) : new Set();
    } catch (err) {
      windows = [];
      selectedKeys = new Set();
      errorMsg = err instanceof Error ? err.message : 'Unable to read open browser tabs';
    } finally {
      loading = false;
    }
  }

  $effect(() => {
    if (open) {
      targetId = untrack(() => defaultChannelId ?? '');
      keepPinned = true;
      submitting = null;
      scan();
    }
  });

  async function executeDump(closeAfter: boolean) {
    if (!target || selectedWindows.length === 0 || tabsToDump.length === 0 || submitting) return;
    submitting = closeAfter ? 'close' : 'keep';
    errorMsg = null;

    const browsers = [...new Set(selectedWindows.map((w) => w.browser).filter(Boolean))];
    const browserLabel = browsers.join(', ');

    try {
      const res = await createTabDump(target.id, {
        browser: browserLabel,
        tabs: tabsToDump.map((t) => ({
          url: t.url,
          title: t.title || undefined,
          pinned: t.pinned
        }))
      });

      // Only close checked browser windows after POST /tab-dumps returns 201 Created.
      if (closeAfter) {
        const closeErrors: string[] = [];
        for (const win of selectedWindows) {
          const urlsToClose = windowDumpableTabs(win).map((t) => t.url);
          if (urlsToClose.length === 0) continue;
          try {
            await closeBrowserWindow({
              browser: win.browser,
              windowId: win.window_id,
              urlsToClose,
              keepPinned
            });
          } catch (closeErr) {
            const msg = closeErr instanceof Error ? closeErr.message : 'could not close window';
            closeErrors.push(`${win.browser}: ${msg}`);
          }
        }
        if (closeErrors.length > 0) {
          onToast?.(
            `Saved ${res.tab_count} tabs, but couldn't close ${closeErrors.length} ${closeErrors.length === 1 ? 'window' : 'windows'} (${closeErrors[0]})`
          );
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
</script>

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
      use:overlayDrag class="fixed inset-0 cursor-default"
    ></button>

    <div
      data-wzyrm-part="modal"
      data-wzyrm-kind="tab-dump"
      tabindex="-1"
      use:focusPanel
      use:escape={() => { if (!submitting) onClose(); }}
      class="relative z-10 w-full max-w-[520px] rounded-xl bg-[var(--bg-elevated)] border border-[var(--border-subtle)] overflow-hidden flex flex-col max-h-[86vh] animate-item-in"
      style="box-shadow: var(--shadow-popover);"
    >
      <div data-tauri-drag-region class="h-12 px-4 border-b border-[var(--border-hairline)] flex items-center justify-between gap-2 shrink-0">
        <div class="flex items-center gap-2 min-w-0">
          <Icon name="browser-tabs" size={15} class="text-[var(--ink-secondary)]" />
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

      <div class="p-4 overflow-y-auto flex-1 space-y-3.5 text-xs">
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
            <div class="text-[13px] font-medium text-[var(--ink-primary)]">{isTauriMacOS() ? 'No open tabs found' : 'Capture tabs with the Mac app or browser extension.'}</div>
          </div>
        {:else}
          {#if windows.length > 1}
            <div class="space-y-1.5">
              <div class="flex items-center justify-between gap-2 flex-wrap">
                <span class="text-[11px] font-medium text-[var(--ink-secondary)]">
                  Windows <span class="font-mono-meta text-[var(--ink-muted)] tabular-nums">({selectedWindows.length}/{windows.length})</span>
                </span>
                <div class="flex items-center gap-1">
                  <button
                    type="button"
                    onclick={selectActiveOnly}
                    class={`h-6 px-2 rounded-md border text-[11px] font-medium transition cursor-pointer ${
                      onlyActiveSelected
                        ? 'border-[var(--border-strong)] bg-[var(--bg-selected)] text-[var(--ink-primary)]'
                        : 'border-[var(--border-hairline)] bg-[var(--bg-canvas)] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:border-[var(--border-subtle)]'
                    }`}
                  >
                    Active only
                  </button>
                  <button
                    type="button"
                    onclick={selectAllWindows}
                    class={`h-6 px-2 rounded-md border text-[11px] font-medium transition cursor-pointer tabular-nums ${
                      allSelected
                        ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent)]'
                        : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[var(--ink-primary)] hover:border-[var(--border-strong)]'
                    }`}
                  >
                    Select all ({windows.length} windows · {allDumpableCount} {allDumpableCount === 1 ? 'tab' : 'tabs'})
                  </button>
                </div>
              </div>

              <div class="max-h-[172px] overflow-y-auto space-y-1.5 pr-0.5">
                {#each windows as win, idx (windowKey(win, idx))}
                  {@const isChecked = selectedKeys.has(windowKey(win, idx))}
                  {@const winTabs = windowDumpableTabs(win)}
                  {@const winDomains = domainCountFor(winTabs)}
                  {@const isActiveWin = win.window_index === 1}
                  <button
                    type="button"
                    role="checkbox"
                    aria-checked={isChecked}
                    onclick={() => toggleWindow(win, idx)}
                    class={`w-full px-2.5 py-2 rounded-lg border text-left flex items-center gap-2.5 transition cursor-pointer ${
                      isChecked
                        ? 'border-[var(--accent-border)] bg-[var(--accent-soft)]/45 text-[var(--ink-primary)]'
                        : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:border-[var(--border-strong)] text-[var(--ink-secondary)]'
                    }`}
                  >
                    <span
                      class={`w-4 h-4 rounded-[4px] border flex items-center justify-center shrink-0 transition ${
                        isChecked
                          ? 'bg-[var(--accent)] border-[var(--accent)] text-[var(--accent-fg)]'
                          : 'border-[var(--border-strong)] bg-[var(--bg-canvas)] text-transparent'
                      }`}
                    >
                      <Icon name="check" size={10} strokeWidth={2.4} />
                    </span>

                    <div class="min-w-0 flex-1">
                      <div class="flex items-center gap-1.5 min-w-0">
                        <span class="text-[12px] font-medium text-[var(--ink-primary)] truncate">{win.browser}</span>
                        {#if isActiveWin}
                          <span class="font-mono-meta text-[10px] px-1.5 py-0.2 rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[var(--ink-secondary)] shrink-0">
                            Active
                          </span>
                        {/if}
                      </div>
                      <div class="text-[11px] text-[var(--ink-muted)] truncate mt-0.5">
                        {win.window_title || `Window ${win.window_index || idx + 1}`}
                      </div>
                    </div>

                    <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] shrink-0 tabular-nums whitespace-nowrap">
                      {winTabs.length} {winTabs.length === 1 ? 'tab' : 'tabs'} · {winDomains} {winDomains === 1 ? 'domain' : 'domains'}
                    </span>
                  </button>
                {/each}
              </div>
            </div>
          {:else}
            {@const single = windows[0]}
            <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/60 px-3 py-2.5 flex items-center justify-between gap-2">
              <div class="min-w-0">
                <div class="flex items-center gap-1.5">
                  <span class="text-[12.5px] font-medium text-[var(--ink-primary)]">{single.browser}</span>
                  {#if single.window_index === 1}
                    <span class="font-mono-meta text-[10px] px-1.5 py-0.2 rounded-sm bg-[var(--bg-canvas)] border border-[var(--border-hairline)] text-[var(--ink-secondary)]">
                      Active
                    </span>
                  {/if}
                </div>
                {#if single.window_title}
                  <div class="text-[11px] text-[var(--ink-muted)] truncate mt-0.5">{single.window_title}</div>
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
                use:autofocus
                bind:value={targetId}
                class="h-8 px-2.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-[12px] font-mono-meta text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)]"
              >
                {#if !target}<option disabled value={targetId}>Choose a channel</option>{/if}
                {#each channels as ch (ch.id)}
                  <option value={ch.id}>{channelLabel(ch)}</option>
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

          {#if windows.length > 1 && selectedWindows.length > 0}
            <div class="flex items-center justify-between gap-2 font-mono-meta text-[11px] text-[var(--ink-secondary)] tabular-nums">
              <span>
                {tabsToDump.length} {tabsToDump.length === 1 ? 'tab' : 'tabs'} · {uniqueDomainsCount} {uniqueDomainsCount === 1 ? 'domain' : 'domains'}{selectedWindows.length > 1 ? ` across ${selectedWindows.length} windows` : ''}
              </span>
              {#if pinnedCount > 0}
                <span class="text-[var(--ink-muted)]">
                  {keepPinned ? `${pinnedCount} pinned kept open` : `${pinnedCount} pinned incl.`}
                </span>
              {/if}
            </div>
          {:else if pinnedCount > 0}
            <p class="text-[11px] font-mono-meta text-[var(--ink-muted)]">
              {keepPinned
                ? `${pinnedCount} pinned ${pinnedCount === 1 ? 'tab' : 'tabs'} will stay open.`
                : `Including ${pinnedCount} pinned ${pinnedCount === 1 ? 'tab' : 'tabs'}.`}
            </p>
          {/if}

          <div class="rounded-lg border border-[var(--border-hairline)] bg-[var(--bg-canvas)] max-h-[176px] overflow-y-auto divide-y divide-[var(--border-hairline)]">
            {#if selectedWindows.length === 0}
              <div class="px-3 py-4 text-center text-[11.5px] text-[var(--ink-muted)]">
                Select a window.
              </div>
            {:else if tabsToDump.length === 0}
              <div class="px-3 py-4 text-center text-[11.5px] text-[var(--ink-muted)]">
                All selected tabs are pinned.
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
            Tabs close only after a successful save.
          </p>
        {/if}
      </div>

      {#if !loading && windows.length > 0}
        <div class="px-4 py-3 border-t border-[var(--border-hairline)] bg-[var(--bg-frame)] flex items-center justify-end gap-2 shrink-0">
          <button
            type="button"
            disabled={!target || selectedWindows.length === 0 || tabsToDump.length === 0 || Boolean(submitting)}
            onclick={() => executeDump(false)}
            class="h-8 px-3 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] hover:border-[var(--border-strong)] text-[12px] font-medium text-[var(--ink-primary)] transition cursor-pointer disabled:opacity-40"
          >
            {submitting === 'keep' ? 'Dumping…' : 'Dump (Keep Open)'}
          </button>
          <button
            type="button"
            disabled={!target || selectedWindows.length === 0 || tabsToDump.length === 0 || Boolean(submitting)}
            onclick={() => executeDump(true)}
            class="h-8 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[12px] font-medium transition cursor-pointer disabled:opacity-40"
          >
            {closeCtaLabel}
          </button>
        </div>
      {/if}
    </div>
  </div>
{/if}
