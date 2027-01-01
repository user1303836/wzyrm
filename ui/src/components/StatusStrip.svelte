<script lang="ts">
  import { openButtonMenu } from '../lib/contextMenu';
  import { useMessageEdits } from '../lib/messageEdits.svelte';
  import { transferSummary } from '../lib/offline';
  import TransferPanel from './TransferPanel.svelte';
  import { version as APP_VERSION } from '../../package.json';
  import type { Channel, QueuedDrop, ServerInfo, StatusResponse, StorageMigrationState } from '../lib/types';
  import { formatBytes } from '../lib/format';
  import { getHubBaseUrl } from '../lib/api';
  import { privateAccessUrl } from '../lib/pairing';
  import {
    computeBatchProgressPercent,
    type ImportBatch
  } from '../lib/discordImport';
  import Icon from './Icon.svelte';

  let {
    appVersion,
    hubNotice,
    onOpenHubNotice,
    updateVersion,
    updating,
    onOpenUpdates,
    wsConnected,
    isOffline,
    offlineDrops = [],
    retryingOutbox = false,
    reconnectingStorage = false,
    status,
    serverInfo,
    migration = null,
    activeImport = null,
    onOpenImport,
    onOpenSetup,
    onOpenSettings,
    onOpenStorage,
    onOpenHotkeys,
    onReconnectStorage,
    onRetryAllOutbox,
    onRetryOutboxItem,
    onDiscardOutboxItem,
    onRestoreOutboxItem,
    onChangeOutboxDestination,
    channels
  }: {
    appVersion?: string;
    hubNotice: string;
    onOpenHubNotice: () => void;
    updateVersion: string;
    updating: boolean;
    onOpenUpdates: () => void;
    wsConnected: boolean;
    isOffline: boolean;
    offlineDrops?: QueuedDrop[];
    retryingOutbox?: boolean;
    reconnectingStorage?: boolean;
    status: StatusResponse | null;
    serverInfo: ServerInfo | null;
    migration?: StorageMigrationState | null;
    activeImport?: ImportBatch | null;
    onOpenImport?: (batch: ImportBatch) => void;
    onOpenSetup: () => void;
    onOpenSettings: () => void;
    onOpenStorage?: () => void;
    onOpenHotkeys: () => void;
    onReconnectStorage?: () => Promise<void> | void;
    channels: Channel[];
    onRetryAllOutbox: () => void;
    onRetryOutboxItem: (id: string) => void;
    onDiscardOutboxItem: (id: string) => void;
    onRestoreOutboxItem: (id: string) => void;
    onChangeOutboxDestination: (id: string, channelId: string) => void;
  } = $props();

  const edits = useMessageEdits();
  const { drafts } = edits.editor;
  const paused = $derived(Array.from($drafts.values()).filter(note =>
    !note.deleted && (!edits.inline || edits.key(edits.inline.id) !== note.key)));
  const editLabel = $derived(paused.length === 1 ? '1 unsaved edit' : `${paused.length} unsaved edits`);

  function resumeEdit(anchor: HTMLButtonElement) {
    if (paused.length === 1) return edits.resume(paused[0].key);
    openButtonMenu(anchor, paused.map(note => ({
      kind: 'action', id: note.key, icon: 'pencil',
      label: (note.body.trim() || note.saved.trim() || 'Empty note').slice(0, 120),
      onSelect: () => edits.resume(note.key)
    })));
  }

  let outboxOpen = $state(false);

  $effect(() => {
    if (offlineDrops.length === 0 && outboxOpen) {
      outboxOpen = false;
    }
  });

  const connectionInfo = $derived.by(() => {
    if (isOffline && !wsConnected) {
      return {
        dot: 'warn' as const,
        label: 'Offline'
      };
    }

    const ts = status?.tailscale;
    if (ts && privateAccessUrl(ts)) {
      const host = ts.dns_name?.replace(/\.$/, '') || ts.tailnet_name || 'Connected';
      return {
        dot: wsConnected ? ('ok' as const) : ('warn' as const),
        label: `Tailscale · ${host}`
      };
    }
    if (ts?.issue || (ts?.connected && ts.embedded_active)) {
      return { dot: 'warn' as const, label: 'Local · Check Tailscale' };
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

  const activeImportPill = $derived.by(() => {
    const b = activeImport;
    if (!b) return null;
    const st = b.status;
    if (
      st !== 'running' &&
      st !== 'paused' &&
      st !== 'rate_limited' &&
      st !== 'rolling_back' &&
      st !== 'completed' &&
      st !== 'partial'
    ) {
      return null;
    }
    const pct = computeBatchProgressPercent(b);
    const items = b.stats?.imported_items ?? 0;
    if (st === 'running') {
      return {
        batch: b,
        tone: 'accent' as const,
        spinning: true,
        label: b.stats?.total_estimated ? `Importing Discord · ${pct}%` : `Importing Discord · ${items.toLocaleString()}`
      };
    }
    if (st === 'rolling_back') {
      return { batch: b, tone: 'warn' as const, spinning: true, label: 'Undoing import…' };
    }
    if (st === 'rate_limited') {
      return { batch: b, tone: 'warn' as const, spinning: false, label: `Import waiting · ${pct}%` };
    }
    if (st === 'paused') {
      return { batch: b, tone: 'warn' as const, spinning: false, label: `Import paused · ${pct}%` };
    }
    return {
      batch: b,
      tone: 'ok' as const,
      spinning: false,
      label: `Imported ${items.toLocaleString()} ${items === 1 ? 'item' : 'items'}`
    };
  });

  const outboxBadge = $derived(offlineDrops.length ? transferSummary(offlineDrops) : null);

  const versionLabel = $derived.by(() => {
    const v = appVersion ?? (status?.hub?.version || serverInfo?.version || APP_VERSION);
    if (!v) return `v${APP_VERSION}`;
    return v.startsWith('v') ? v : `v${v}`;
  });
</script>

<footer
  data-wzyrm-part="status-strip"
  class:busy={!!(paused.length || outboxBadge || activeImportPill || activeMigration || migrationCleanupReady || storageOffline || hubNotice || updateVersion || updating)}
  style:z-index={outboxOpen ? 60 : undefined}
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
        class="inline-flex items-center gap-1.5 px-1.5 py-0.5 rounded-sm bg-[var(--accent-soft)] text-[var(--accent)] hover:bg-[var(--accent-soft-hover)] hover:text-[var(--accent-hover-ink)] transition cursor-pointer shrink-0 font-mono-meta text-[10.5px]"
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
        class="inline-flex items-center gap-1.5 px-1.5 py-0.5 rounded-sm bg-[var(--status-ok-soft)] text-[var(--status-ok-ink)] status-action transition cursor-pointer shrink-0 font-mono-meta text-[10.5px]"
        title="Files moved and verified — review cleanup options"
      >
        <span class="w-1.5 h-1.5 rounded-full bg-[var(--status-ok)] shrink-0"></span>
        <span class="truncate">Files moved · Free up space</span>
      </button>
    {:else if storageOffline}
      <span class="w-px h-3 bg-[var(--border-subtle)] shrink-0"></span>
      <button
        type="button"
        data-storage-offline="true"
        disabled={reconnectingStorage}
        onclick={() => onReconnectStorage?.()}
        class="inline-flex items-center gap-1.5 px-1.5 py-0.5 rounded-sm bg-[var(--status-warn-soft)] text-[var(--status-warn-ink)] status-action transition cursor-pointer shrink-0 font-mono-meta text-[10.5px] disabled:opacity-60"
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

    {#if paused.length}
      <button type="button" aria-label={editLabel} aria-haspopup={paused.length > 1 ? 'menu' : 'dialog'}
        title="Resume an unsaved edit" onclick={e => resumeEdit(e.currentTarget)}
        class="inline-flex items-center gap-1 shrink-0 rounded-sm px-1.5 py-0.5 text-[var(--ink-secondary)] hover:bg-[var(--bg-hover)] cursor-pointer">
        <Icon name="pencil" size={12} />
        <span class="truncate">{editLabel}</span>
      </button>
    {/if}

    {#if activeImportPill}
      <span class="w-px h-3 bg-[var(--border-subtle)] shrink-0"></span>
      <button
        type="button"
        data-import-status-strip="true"
        onclick={() => onOpenImport?.(activeImportPill.batch)}
        class={`inline-flex items-center gap-1.5 px-1.5 py-0.5 rounded-sm transition-colors duration-100 cursor-pointer shrink-0 font-mono-meta text-[10.5px] ${
          activeImportPill.tone === 'accent'
            ? 'bg-[var(--accent-soft)] text-[var(--accent)] hover:bg-[var(--accent-soft-hover)] hover:text-[var(--accent-hover-ink)]'
            : activeImportPill.tone === 'warn'
              ? 'bg-[var(--status-warn-soft)] text-[var(--status-warn-ink)] status-action'
              : 'bg-[var(--status-ok-soft)] text-[var(--status-ok-ink)] status-action'
        }`}
        title={`Discord import: ${activeImportPill.batch.label || 'Open progress'}`}
      >
        {#if activeImportPill.spinning}
          <svg class="w-2.5 h-2.5 wzyrm-spin shrink-0" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.25" stroke-width="1.6" />
            <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
          </svg>
        {:else}
          <span
            class={`w-1.5 h-1.5 rounded-full shrink-0 ${
              activeImportPill.tone === 'ok' ? 'bg-[var(--status-ok)]' : 'bg-[var(--status-warn)]'
            }`}
          ></span>
        {/if}
        <span class="truncate max-w-[220px]">{activeImportPill.label}</span>
      </button>
    {/if}

    {#if outboxBadge}
      <span class="w-px h-3 bg-[var(--border-subtle)] shrink-0"></span>
      <div class="relative shrink-0 min-w-0">
        <button
          type="button"
          data-outbox-trigger="true"
          aria-expanded={outboxOpen}
          aria-haspopup="dialog"
          onclick={() => (outboxOpen = !outboxOpen)}
          class={`inline-flex items-center gap-1.5 px-1.5 py-0.5 rounded-sm font-mono-meta text-[10.5px] transition cursor-pointer ${
            outboxBadge.tone === 'danger'
              ? 'bg-[var(--status-danger-soft)] text-[var(--status-danger-ink)] status-action'
              : 'bg-[var(--status-warn-soft)] text-[var(--status-warn-ink)] status-action'
          }`}
          title="Transfers"
        >
          <span
            class={`w-1.5 h-1.5 rounded-full ${
              outboxBadge.tone === 'danger' ? 'bg-[var(--status-danger)]' : 'bg-[var(--status-warn)]'
            }`}
          ></span>
          <span class="truncate">{outboxBadge.label}</span>
        </button>

        {#if outboxOpen}
          <TransferPanel drops={offlineDrops} {channels} busy={retryingOutbox} onClose={() => outboxOpen = false}
            onSetup={onOpenSetup} onRetryAll={onRetryAllOutbox} onRetry={onRetryOutboxItem}
            onDiscard={onDiscardOutboxItem} onRestore={onRestoreOutboxItem} onDestination={onChangeOutboxDestination} />
        {/if}
      </div>
    {/if}
  </div>

  <div class="flex items-center gap-1.5 shrink-0">
    {#if hubNotice}
      <button type="button" onclick={onOpenHubNotice} title={hubNotice}
        class="inline-flex items-center gap-1 rounded-sm px-1.5 py-0.5 text-[var(--status-warn-ink)] bg-[var(--status-warn-soft)] status-action cursor-pointer">
        <Icon name="alert-circle" size={12} />Older hub
      </button>
    {/if}
    <span class:hidden={!!(updateVersion || updating) && !!outboxBadge}
      class="sm:inline font-mono-meta text-[10.5px] text-[var(--ink-muted)] px-1.5 py-0.5 rounded-sm bg-[var(--bg-subtle)]">
      # {versionLabel}
    </span>
    {#if updateVersion || updating}
      <button type="button" onclick={onOpenUpdates} title="View updates in Settings"
        class="inline-flex items-center gap-1 max-w-[50vw] sm:max-w-[40vw] px-1.5 py-0.5 rounded-sm bg-[var(--bg-selected)] text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer">
        <Icon name="download" size={12} />
        <span class="truncate font-mono-meta text-[10.5px]">{updating ? 'Updating…' : `Update · v${updateVersion}`}</span>
      </button>
    {/if}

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

<style>
  @media (width < 40rem) {
    footer { padding-inline: 12px 6px; gap: 6px; }
    footer > div { gap: 4px; }
    footer > div:first-child > :is(button, div) { min-width: 0; flex-shrink: 1; }
    footer > div > button, [data-outbox-trigger] { white-space: nowrap; }
    [data-outbox-trigger] { max-width: 100%; }
    footer.busy > div:last-child > span { display: none; }
    footer > div:last-child > button:last-child { width: 28px; height: 24px; }
  }
</style>
