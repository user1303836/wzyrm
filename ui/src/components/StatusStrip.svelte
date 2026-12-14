<script lang="ts">
  import { version as APP_VERSION } from '../../package.json';
  import type { QueuedDrop, ServerInfo, StatusResponse, StorageMigrationState } from '../lib/types';
  import { formatBytes, formatRelativeDate } from '../lib/format';
  import { getHubBaseUrl } from '../lib/api';
  import Icon from './Icon.svelte';

  let {
    wsConnected,
    isOffline,
    offlineDrops = [],
    retryingOutbox = false,
    reconnectingStorage = false,
    status,
    serverInfo,
    migration = null,
    onOpenSetup,
    onOpenSettings,
    onOpenStorage,
    onOpenHotkeys,
    onReconnectStorage,
    onRetryAllOutbox,
    onRetryOutboxItem,
    onDiscardOutboxItem
  }: {
    wsConnected: boolean;
    isOffline: boolean;
    offlineDrops?: QueuedDrop[];
    retryingOutbox?: boolean;
    reconnectingStorage?: boolean;
    status: StatusResponse | null;
    serverInfo: ServerInfo | null;
    migration?: StorageMigrationState | null;
    onOpenSetup: () => void;
    onOpenSettings: () => void;
    onOpenStorage?: () => void;
    onOpenHotkeys: () => void;
    onReconnectStorage?: () => Promise<void> | void;
    onRetryAllOutbox?: () => Promise<void> | void;
    onRetryOutboxItem?: (id: string) => Promise<void> | void;
    onDiscardOutboxItem?: (id: string) => Promise<void> | void;
  } = $props();

  let outboxOpen = $state(false);

  $effect(() => {
    if (offlineDrops.length === 0 && outboxOpen) {
      outboxOpen = false;
    }
  });

  $effect(() => {
    if (!outboxOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        outboxOpen = false;
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  });

  const connectionInfo = $derived.by(() => {
    if (isOffline && !wsConnected) {
      return {
        dot: 'warn' as const,
        label: 'Offline'
      };
    }

    const ts = status?.tailscale;
    if (ts?.serve_active) {
      const host = ts.dns_name?.replace(/\.$/, '') || ts.tailnet_name || 'Connected';
      return {
        dot: wsConnected ? ('ok' as const) : ('warn' as const),
        label: `Tailscale · ${host}`
      };
    }
    if (ts?.connected) {
      return {
        dot: wsConnected ? ('ok' as const) : ('warn' as const),
        label: wsConnected ? 'Local · Tailscale ready' : 'Connecting...'
      };
    }

    const customBase = getHubBaseUrl();
    if (customBase && !customBase.includes('127.0.0.1') && !customBase.includes('localhost')) {
      try {
        const u = new URL(customBase);
        return {
          dot: wsConnected ? ('ok' as const) : ('warn' as const),
          label: `Connected · ${u.host}`
        };
      } catch {}
    }

    return {
      dot: wsConnected ? ('ok' as const) : ('warn' as const),
      label: wsConnected ? 'Local only' : 'Connecting...'
    };
  });

  const storageOffline = $derived(status?.storage?.available === false);

  const activeMigration = $derived.by(() => {
    const ph = migration?.phase;
    if (
      ph === 'inspecting' ||
      ph === 'inventory' ||
      ph === 'copying' ||
      ph === 'verifying' ||
      ph === 'catching_up' ||
      ph === 'switching'
    ) {
      return migration;
    }
    return null;
  });

  const migrationCleanupReady = $derived(
    Boolean(
      migration &&
        migration.phase === 'completed' &&
        !migration.cleaned_up &&
        migration.can_cleanup &&
        (migration.reclaimable_bytes ?? 0) > 0
    )
  );

  const storageOfflineLabel = $derived.by(() => {
    const st = status?.storage;
    if (!st || st.available !== false) return '';
    if (reconnectingStorage) return 'Reconnecting storage…';
    const vol = st.volume_label?.trim() || 'Storage';
    const spooled = st.spooled_count ?? 0;
    if (spooled > 0) {
      return `${vol} unavailable · ${spooled} saved locally`;
    }
    return `${vol} unavailable · Reconnect`;
  });

  const storageLabel = $derived.by(() => {
    const st = status?.storage;
    if (st) {
      const backend = st.volume_label?.trim() || (st.backend === 's3' ? 'S3/R2' : 'Local');
      const cow = st.backend !== 's3' && !st.volume_label && st.cow_enabled ? ' · CoW' : '';
      const bytes = st.total_bytes > 0 ? ` · ${formatBytes(st.total_bytes)}` : '';
      return `${backend}${cow}${bytes}`;
    }
    if (serverInfo) {
      return serverInfo.storage_backend === 's3' ? 'S3/R2' : 'Local';
    }
    return '';
  });

  const storageTooltip = $derived.by(() => {
    const st = status?.storage;
    if (!st) return 'Storage & Hub Settings';
    if (st.available === false) {
      return `${st.offline_reason || 'Storage volume is disconnected'} — click to reconnect`;
    }
    const parts = [st.volume_label || st.backend];
    if (st.free_bytes && st.free_bytes > 0) {
      parts.push(`${formatBytes(st.free_bytes)} free`);
    }
    if ((st.spooled_count ?? 0) > 0) {
      parts.push(`${st.spooled_count} syncing from local spool`);
    }
    return parts.join(' · ');
  });

  const needsAttentionCount = $derived(
    offlineDrops.filter((d) => d.state === 'needs_attention').length
  );
  const authBlockedCount = $derived(
    offlineDrops.filter((d) => d.state === 'auth_required').length
  );

  const outboxBadge = $derived.by(() => {
    const n = offlineDrops.length;
    if (n === 0) return null;
    if (needsAttentionCount > 0) {
      return {
        tone: 'danger' as const,
        label: n === 1 ? '1 needs attention' : `${n} need attention`
      };
    }
    if (authBlockedCount > 0) {
      return {
        tone: 'warn' as const,
        label: `${n} waiting · Sign in`
      };
    }
    return {
      tone: 'warn' as const,
      label: `${n} queued`
    };
  });

  const versionLabel = $derived.by(() => {
    const v = status?.hub?.version || serverInfo?.version || APP_VERSION;
    return v.startsWith('v') ? v : `v${v}`;
  });
</script>

<footer
  data-wzyrm-part="status-strip"
  class="relative h-[26px] w-full shrink-0 border-t border-[var(--border-hairline)] bg-[var(--bg-frame)] px-3 pb-px flex items-center justify-between gap-3 text-[11px] leading-4 text-[var(--ink-muted)] select-none z-20"
>
  <div class="flex items-center gap-1.5 min-w-0">
    <!-- Connection / Tailscale status atom -->
    <button
      type="button"
      onclick={onOpenSetup}
      class="inline-flex items-center gap-1.5 px-1.5 py-0.5 -ml-1.5 rounded-sm hover:bg-[var(--bg-hover)] hover:text-[var(--ink-primary)] transition cursor-pointer min-w-0"
      title="Hub connection & Tailscale setup"
    >
      <span
        class={`w-1.5 h-1.5 rounded-full shrink-0 ${
          connectionInfo.dot === 'ok' ? 'bg-[var(--status-ok)]' : 'bg-[var(--status-warn)]'
        }`}
      ></span>
      <span class="truncate">{connectionInfo.label}</span>
    </button>

    {#if activeMigration}
      <span class="w-px h-3 bg-[var(--border-subtle)] shrink-0"></span>
      <button
        type="button"
        data-storage-migration-strip="true"
        onclick={() => (onOpenStorage ? onOpenStorage() : onOpenSettings())}
        class="inline-flex items-center gap-1.5 px-1.5 py-0.5 rounded-sm bg-[var(--accent-soft)] text-[var(--accent)] hover:bg-[var(--accent-soft-hover)] transition cursor-pointer shrink-0 font-mono-meta text-[10.5px]"
        title="View storage migration progress"
      >
        <svg class="w-2.5 h-2.5 wzyrm-spin shrink-0" viewBox="0 0 16 16" fill="none" aria-hidden="true">
          <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.25" stroke-width="1.6" />
          <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
        </svg>
        <span class="truncate max-w-[260px]">
          Moving files to {activeMigration.volume_label || 'new location'} · {Math.round(activeMigration.percent)}%
        </span>
      </button>
    {:else if migrationCleanupReady}
      <span class="w-px h-3 bg-[var(--border-subtle)] shrink-0"></span>
      <button
        type="button"
        data-storage-migration-ready="true"
        onclick={() => (onOpenStorage ? onOpenStorage() : onOpenSettings())}
        class="inline-flex items-center gap-1.5 px-1.5 py-0.5 rounded-sm bg-[var(--status-ok-soft)] text-[var(--status-ok)] hover:opacity-85 transition cursor-pointer shrink-0 font-mono-meta text-[10.5px]"
        title="Files moved and verified — review cleanup options"
      >
        <span class="w-1.5 h-1.5 rounded-full bg-[var(--status-ok)] shrink-0"></span>
        <span>Files moved · Free up space</span>
      </button>
    {:else if storageOffline}
      <span class="w-px h-3 bg-[var(--border-subtle)] shrink-0"></span>
      <button
        type="button"
        data-storage-offline="true"
        disabled={reconnectingStorage}
        onclick={() => onReconnectStorage?.()}
        class="inline-flex items-center gap-1.5 px-1.5 py-0.5 rounded-sm bg-[var(--status-warn-soft)] text-[var(--status-warn)] hover:opacity-85 transition cursor-pointer shrink-0 font-mono-meta text-[10.5px] disabled:opacity-60"
        title={storageTooltip}
      >
        <span class="w-1.5 h-1.5 rounded-full bg-[var(--status-warn)] shrink-0"></span>
        <span class="truncate max-w-[260px]">{storageOfflineLabel}</span>
      </button>
    {:else if storageLabel}
      <span class="hidden sm:block w-px h-3 bg-[var(--border-subtle)] shrink-0"></span>
      <button
        type="button"
        data-storage-strip-trigger="true"
        onclick={() => (onOpenStorage ? onOpenStorage() : onOpenSettings())}
        class="hidden sm:inline-flex min-w-0 items-center gap-1.5 px-1.5 py-0.5 rounded-sm hover:bg-[var(--bg-hover)] hover:text-[var(--ink-primary)] transition cursor-pointer font-mono-meta text-[11px]"
        title={storageTooltip}
      >
        <Icon name="hard-drive" size={12} strokeWidth={1.6} />
        <span class="truncate">{storageLabel}</span>
      </button>
    {/if}

    {#if outboxBadge}
      <span class="w-px h-3 bg-[var(--border-subtle)] shrink-0"></span>
      <div class="relative shrink-0">
        <button
          type="button"
          data-outbox-trigger="true"
          aria-expanded={outboxOpen}
          aria-haspopup="dialog"
          onclick={() => (outboxOpen = !outboxOpen)}
          class={`inline-flex items-center gap-1.5 px-1.5 py-0.5 rounded-sm font-mono-meta text-[10.5px] transition cursor-pointer ${
            outboxBadge.tone === 'danger'
              ? 'bg-[var(--status-danger-soft)] text-[var(--status-danger)] hover:opacity-85'
              : 'bg-[var(--status-warn-soft)] text-[var(--status-warn)] hover:opacity-85'
          }`}
          title="View offline outbox (retry or discard queued captures)"
        >
          <span
            class={`w-1.5 h-1.5 rounded-full ${
              outboxBadge.tone === 'danger' ? 'bg-[var(--status-danger)]' : 'bg-[var(--status-warn)]'
            }`}
          ></span>
          <span>{outboxBadge.label}</span>
        </button>

        {#if outboxOpen}
          <button
            type="button"
            aria-label="Close outbox"
            onclick={() => (outboxOpen = false)}
            class="fixed inset-0 z-30 cursor-default"
          ></button>

          <div
            data-outbox-popover="true"
            role="dialog"
            aria-label="Offline Outbox"
            class="absolute left-0 bottom-[calc(100%+8px)] z-40 w-[348px] max-w-[calc(100vw-24px)] rounded-xl bg-[var(--bg-elevated)] border border-[var(--border-subtle)] overflow-hidden text-xs animate-item-in"
            style="box-shadow: var(--shadow-popover);"
          >
            <div class="px-3 py-2.5 border-b border-[var(--border-hairline)] flex items-center justify-between gap-2">
              <div class="flex items-center gap-1.5 min-w-0">
                <span class="text-[12.5px] font-semibold text-[var(--ink-primary)]">Outbox</span>
                <span class="font-mono-meta text-[10.5px] px-1.5 py-0.2 rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-muted)] tabular-nums">
                  {offlineDrops.length}
                </span>
              </div>
              <div class="flex items-center gap-1">
                {#if onRetryAllOutbox}
                  <button
                    type="button"
                    data-outbox-retry-all="true"
                    disabled={retryingOutbox}
                    onclick={() => onRetryAllOutbox()}
                    class="h-6 px-2 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11px] font-medium transition cursor-pointer disabled:opacity-50"
                  >
                    {retryingOutbox ? 'Retrying…' : 'Retry all'}
                  </button>
                {/if}
                <button
                  type="button"
                  onclick={() => (outboxOpen = false)}
                  class="p-1 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
                  aria-label="Close outbox"
                >
                  <Icon name="x" size={12} />
                </button>
              </div>
            </div>

            {#if authBlockedCount > 0}
              <div class="px-3 py-2 bg-[var(--status-warn-soft)] border-b border-[var(--border-hairline)] flex items-center justify-between gap-2">
                <span class="text-[11px] text-[var(--status-warn)]">
                  Hub requires sign-in or access token before syncing.
                </span>
                <button
                  type="button"
                  onclick={() => {
                    outboxOpen = false;
                    onOpenSetup();
                  }}
                  class="px-2 py-0.5 rounded-sm bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-[11px] font-medium text-[var(--ink-primary)] cursor-pointer shrink-0"
                >
                  Hub Setup
                </button>
              </div>
            {/if}

            <div class="max-h-[280px] overflow-y-auto divide-y divide-[var(--border-hairline)]">
              {#each offlineDrops as drop (drop.id)}
                {@const totalBytes = drop.files.reduce((s, f) => s + f.size, 0)}
                <div class="px-3 py-2.5 space-y-1.5" data-outbox-item={drop.id}>
                  <div class="flex items-center justify-between gap-2 text-[10.5px] font-mono-meta">
                    <div class="flex items-center gap-1.5 min-w-0">
                      <span class="text-[var(--ink-secondary)]">#{drop.channelSlug}</span>
                      <span class="text-[var(--ink-muted)]">· {formatRelativeDate(drop.createdAt)}</span>
                    </div>
                    <span
                      class={`px-1.5 py-0.2 rounded-sm shrink-0 ${
                        drop.state === 'needs_attention'
                          ? 'bg-[var(--status-danger-soft)] text-[var(--status-danger)]'
                          : 'bg-[var(--status-warn-soft)] text-[var(--status-warn)]'
                      }`}
                    >
                      {drop.state === 'auth_required'
                        ? 'Sign in'
                        : drop.state === 'needs_attention'
                          ? 'Needs attention'
                          : 'Queued'}
                    </span>
                  </div>

                  {#if drop.body}
                    <div class="text-[12px] text-[var(--ink-primary)] line-clamp-2 break-words">
                      {drop.body}
                    </div>
                  {/if}

                  {#if drop.files.length > 0}
                    <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">
                      {drop.files.length === 1
                        ? `${drop.files[0].name} · ${formatBytes(totalBytes)}`
                        : `${drop.files.length} files · ${formatBytes(totalBytes)}`}
                    </div>
                  {/if}

                  {#if drop.lastError}
                    <div class="font-mono-meta text-[10.5px] text-[var(--status-danger)] break-words leading-snug">
                      {drop.lastError}
                    </div>
                  {/if}

                  <div class="pt-0.5 flex items-center justify-end gap-1.5">
                    {#if onRetryOutboxItem}
                      <button
                        type="button"
                        data-outbox-retry={drop.id}
                        disabled={retryingOutbox}
                        onclick={() => onRetryOutboxItem(drop.id)}
                        class="h-6 px-2 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] font-medium text-[var(--ink-primary)] transition cursor-pointer disabled:opacity-50"
                      >
                        Retry
                      </button>
                    {/if}
                    {#if onDiscardOutboxItem}
                      <button
                        type="button"
                        data-outbox-discard={drop.id}
                        onclick={() => onDiscardOutboxItem(drop.id)}
                        class="h-6 px-2 rounded-md text-[11px] font-medium text-[var(--ink-muted)] hover:text-[var(--status-danger)] hover:bg-[var(--status-danger-soft)] transition cursor-pointer"
                      >
                        Discard
                      </button>
                    {/if}
                  </div>
                </div>
              {/each}
            </div>
          </div>
        {/if}
      </div>
    {/if}
  </div>

  <div class="flex items-center gap-1.5 shrink-0">
    <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] px-1.5 py-0.5 rounded-sm bg-[var(--bg-subtle)]">
      # {versionLabel}
    </span>

    <button
      type="button"
      onclick={onOpenHotkeys}
      class="inline-flex items-center justify-center w-5 h-5 rounded-sm hover:bg-[var(--bg-hover)] hover:text-[var(--ink-primary)] transition cursor-pointer"
      title="Keyboard shortcuts (?)"
      aria-label="Keyboard shortcuts"
    >
      <Icon name="help" size={12} strokeWidth={1.6} />
    </button>
  </div>
</footer>
