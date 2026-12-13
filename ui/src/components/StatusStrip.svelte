<script lang="ts">
  import type { ServerInfo, StatusResponse } from '../lib/types';
  import { formatBytes } from '../lib/format';
  import { getHubBaseUrl } from '../lib/api';
  import Icon from './Icon.svelte';

  let {
    wsConnected,
    isOffline,
    offlineCount,
    status,
    serverInfo,
    onOpenSetup,
    onOpenSettings,
    onOpenHotkeys
  }: {
    wsConnected: boolean;
    isOffline: boolean;
    offlineCount: number;
    status: StatusResponse | null;
    serverInfo: ServerInfo | null;
    onOpenSetup: () => void;
    onOpenSettings: () => void;
    onOpenHotkeys: () => void;
  } = $props();

  const connectionInfo = $derived.by(() => {
    if (isOffline && !wsConnected) {
      return {
        dot: 'warn' as const,
        label: 'Offline'
      };
    }

    const ts = status?.tailscale;
    if (ts && (ts.serve_active || ts.connected)) {
      const host = ts.dns_name?.replace(/\.$/, '') || ts.tailnet_name || 'Connected';
      return {
        dot: wsConnected ? ('ok' as const) : ('warn' as const),
        label: `Tailscale · ${host}`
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

  const storageLabel = $derived.by(() => {
    const st = status?.storage;
    if (st) {
      const backend = st.backend === 's3' ? 'S3/R2' : 'Local';
      const cow = st.backend !== 's3' && st.cow_enabled ? ' · CoW' : '';
      const bytes = st.total_bytes > 0 ? ` · ${formatBytes(st.total_bytes)}` : '';
      return `${backend}${cow}${bytes}`;
    }
    if (serverInfo) {
      return serverInfo.storage_backend === 's3' ? 'S3/R2' : 'Local';
    }
    return '';
  });

  const versionLabel = $derived.by(() => {
    const v = status?.hub?.version || serverInfo?.version || '0.1.0';
    return v.startsWith('v') ? v : `v${v}`;
  });
</script>

<footer
  data-wzyrm-part="status-strip"
  class="h-[26px] w-full shrink-0 border-t border-[var(--border-hairline)] bg-[var(--bg-frame)] px-3 flex items-center justify-between gap-3 text-[11px] text-[var(--ink-muted)] select-none z-20"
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

    {#if storageLabel}
      <span class="w-px h-3 bg-[var(--border-subtle)] shrink-0"></span>
      <button
        type="button"
        onclick={onOpenSettings}
        class="hidden sm:inline-flex items-center gap-1.5 px-1.5 py-0.5 rounded-sm hover:bg-[var(--bg-hover)] hover:text-[var(--ink-primary)] transition cursor-pointer shrink-0 font-mono-meta text-[11px]"
        title="Storage & Hub Settings"
      >
        <Icon name="hard-drive" size={11} strokeWidth={1.6} />
        <span>{storageLabel}</span>
      </button>
    {/if}

    {#if offlineCount > 0}
      <span class="w-px h-3 bg-[var(--border-subtle)] shrink-0"></span>
      <span
        class="inline-flex items-center gap-1.5 px-1.5 py-0.5 rounded-sm bg-[var(--status-warn-soft)] text-[var(--status-warn)] font-mono-meta text-[10.5px] shrink-0"
        title="Drops queued offline; will sync automatically on reconnect"
      >
        <span class="w-1.5 h-1.5 rounded-full bg-[var(--status-warn)]"></span>
        {offlineCount} queued
      </span>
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
