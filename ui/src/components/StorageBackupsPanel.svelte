<script lang="ts">
  import { autofocus, escape, restoreFocus } from '../lib/focus';
  import { onDestroy, onMount } from 'svelte';
  import type {
    BackupInspectResponse,
    BackupStatus,
    HandoffInspectResponse,
    HandoffState,
    NearbyHub,
    StatusResponse,
    StorageInspectResponse,
    StorageMigrationState,
    StorageVolume
  } from '../lib/types';
  import {
    cancelStorageMigration,
    cleanupStorageMigration,
    discoverNearbyHubs,
    getBackupStatus,
    getLibraryHandoffStatus,
    getStorageMigration,
    inspectBackup,
    inspectLibraryHandoff,
    inspectStorageDestination,
    listStorageVolumes,
    restoreBackup,
    runBackupNow,
    startLibraryHandoff,
    startStorageMigration,
    updateBackupConfig
  } from '../lib/api';
  import { formatBytes, formatRelativeDate } from '../lib/format';
  import { isTauri, pickFolder } from '../lib/native';
  import Icon, { type IconName } from './Icon.svelte';

  let {
    status,
    migration = null,
    liveBackupStatus = null,
    liveHandoff = null,
    reconnectingStorage = false,
    offlineCachedBlobs = 0,
    offlineCachedBytes = 0,
    initialAction = 'none',
    onRefreshStatus,
    onReconnectStorage,
    onMigrationChange,
    onHandoffChange,
    onSwitchToHub,
    onLibraryRestored,
    onToast
  }: {
    status: StatusResponse | null;
    migration?: StorageMigrationState | null;
    liveBackupStatus?: BackupStatus | null;
    liveHandoff?: HandoffState | null;
    reconnectingStorage?: boolean;
    offlineCachedBlobs?: number;
    offlineCachedBytes?: number;
    initialAction?: 'none' | 'restore';
    onRefreshStatus?: (force?: boolean) => Promise<void> | void;
    onReconnectStorage?: () => Promise<void> | void;
    onMigrationChange?: (next: StorageMigrationState | null) => void;
    onHandoffChange?: (next: HandoffState | null) => void;
    onSwitchToHub?: (targetUrl: string, token?: string | null) => Promise<void> | void;
    onLibraryRestored?: () => Promise<void> | void;
    onToast?: (msg: string) => void;
  } = $props();

  const inTauri = isTauri();
  const isMac = typeof navigator !== 'undefined' && /Mac/i.test(navigator.platform || navigator.userAgent || '');

  let volumes = $state<StorageVolume[]>([]);
  let loadingVolumes = $state(false);
  let changingLocation = $state(false);
  let customTargetPath = $state('');
  let customVolumeLabel = $state('');
  let inspectingTarget = $state(false);
  let inspectResult = $state<StorageInspectResponse | null>(null);
  let inspectError = $state<string | null>(null);
  let startingMigration = $state(false);
  let cancellingMigration = $state(false);
  let cleaningUp = $state(false);
  let cleanupDismissed = $state(false);

  let backupStatus = $state<BackupStatus | null>(null);
  let loadingBackup = $state(false);
  let editingBackupDest = $state(false);
  let backupDestPath = $state('');
  let backupDestLabel = $state('');
  let savingBackupConfig = $state(false);
  let runningBackup = $state(false);
  let backupError = $state<string | null>(null);

  let restoreOpen = $state(false);
  let restorePath = $state('');
  let inspectingRestore = $state(false);
  let restoreInspect = $state<BackupInspectResponse | null>(null);
  let selectedSnapshot = $state('');
  let restoreCopyBlobs = $state(true);
  let restoring = $state(false);
  let restoreError = $state<string | null>(null);

  const DOCKER_SNIPPET = `docker run -d --name wzyrm --restart unless-stopped \\
  -p 7433:7433 -v ./wzyrm-data:/data \\
  -e WZYRM_SERVER_ROLE=nas \\
  ghcr.io/user1303836/wzyrm:latest`;

  let handoffOpen = $state(false);
  let copiedDocker = $state(false);
  let nearbyHubs = $state<NearbyHub[]>([]);
  let scanningNearby = $state(false);
  let handoffUrl = $state('');
  let handoffToken = $state('');
  let showHandoffToken = $state(false);
  let handoffRetireSource = $state(true);
  let inspectingHandoff = $state(false);
  let handoffInspect = $state<HandoffInspectResponse | null>(null);
  let handoffError = $state<string | null>(null);
  let startingHandoff = $state(false);
  let handoffState = $state<HandoffState | null>(null);
  let switchingHub = $state(false);
  let handoffPollTimer: ReturnType<typeof setInterval> | null = null;

  const effectiveHandoff = $derived(liveHandoff ?? handoffState);
  const handoffActive = $derived(
    Boolean(
      effectiveHandoff &&
        ['inspecting', 'transferring_blobs', 'snapshotting', 'committing', 'retiring'].includes(
          effectiveHandoff.phase
        )
    )
  );
  const handoffCompleted = $derived(effectiveHandoff?.phase === 'completed');
  const handoffTargetDisplay = $derived.by(() => {
    const raw = effectiveHandoff?.target_url || handoffInspect?.target_url || handoffUrl.trim();
    if (!raw) return 'new hub';
    const matched = nearbyHubs.find((h) => h.url === raw);
    if (matched?.name) return matched.name;
    try {
      return new URL(raw).host;
    } catch {
      return raw;
    }
  });
  const handoffPhaseLabel = $derived.by(() => {
    const h = effectiveHandoff;
    if (!h) return '';
    switch (h.phase) {
      case 'inspecting':
        return `Checking ${handoffTargetDisplay}…`;
      case 'transferring_blobs':
        return `Transferring files to ${handoffTargetDisplay} · ${Math.round(h.percent || 0)}%`;
      case 'snapshotting':
        return 'Preparing verified database snapshot…';
      case 'committing':
        return `Finalizing library on ${handoffTargetDisplay}…`;
      case 'retiring':
        return 'Updating host handoff status…';
      default:
        return '';
    }
  });

  function stopHandoffPoll() {
    if (handoffPollTimer) {
      clearInterval(handoffPollTimer);
      handoffPollTimer = null;
    }
  }

  onDestroy(() => {
    stopHandoffPoll();
  });

  function ensureHandoffPoll() {
    if (handoffPollTimer) return;
    handoffPollTimer = setInterval(async () => {
      try {
        const st = await getLibraryHandoffStatus();
        handoffState = st;
        onHandoffChange?.(st);
        if (
          st.phase === 'completed' ||
          st.phase === 'failed' ||
          st.phase === 'cancelled' ||
          st.phase === 'idle'
        ) {
          stopHandoffPoll();
          if (st.phase === 'completed') {
            await onRefreshStatus?.(true);
          }
        }
      } catch {}
    }, 1200);
  }

  async function scanNearbyForHandoff() {
    if (scanningNearby) return;
    scanningNearby = true;
    try {
      const res = await discoverNearbyHubs();
      nearbyHubs = res.hubs ?? [];
    } catch {
      nearbyHubs = [];
    } finally {
      scanningNearby = false;
    }
  }

  async function copyDockerSnippet() {
    try {
      await navigator.clipboard.writeText(DOCKER_SNIPPET);
      copiedDocker = true;
      setTimeout(() => (copiedDocker = false), 1500);
    } catch {}
  }

  async function handleInspectHandoff(targetUrl?: string) {
    const url = (targetUrl ?? handoffUrl).trim();
    if (!url || inspectingHandoff) return;
    handoffUrl = url;
    inspectingHandoff = true;
    handoffError = null;
    handoffInspect = null;
    try {
      const res = await inspectLibraryHandoff(url, handoffToken.trim() || undefined);
      handoffInspect = res;
      if (!res.ok) {
        handoffError = res.error || 'Could not reach destination hub';
      }
    } catch (err) {
      handoffError = err instanceof Error ? err.message : 'Could not inspect destination hub';
    } finally {
      inspectingHandoff = false;
    }
  }

  async function handleStartHandoff() {
    if (!handoffInspect?.ok || startingHandoff) return;
    startingHandoff = true;
    handoffError = null;
    try {
      const st = await startLibraryHandoff({
        target_url: handoffInspect.target_url || handoffUrl.trim(),
        token: handoffToken.trim() || undefined,
        retire_source: handoffRetireSource
      });
      handoffState = st;
      onHandoffChange?.(st);
      if (
        st.phase === 'inspecting' ||
        st.phase === 'transferring_blobs' ||
        st.phase === 'snapshotting' ||
        st.phase === 'committing' ||
        st.phase === 'retiring'
      ) {
        ensureHandoffPoll();
      } else if (st.phase === 'completed') {
        await onRefreshStatus?.(true);
      }
      onToast?.('Moving library to destination hub…');
    } catch (err) {
      handoffError = err instanceof Error ? err.message : 'Could not start library move';
    } finally {
      startingHandoff = false;
    }
  }

  async function handleSwitchToMovedHub() {
    const targetUrl = effectiveHandoff?.target_url || handoffInspect?.target_url || handoffUrl.trim();
    if (!targetUrl || switchingHub || !onSwitchToHub) return;
    switchingHub = true;
    try {
      await onSwitchToHub(targetUrl, handoffToken.trim() || null);
    } finally {
      switchingHub = false;
    }
  }

  const storageInfo = $derived(status?.storage ?? null);
  const storageAvailable = $derived(storageInfo?.available !== false);
  const currentLocationName = $derived(
    storageInfo?.volume_label?.trim() || (isMac ? 'This Mac' : 'This computer')
  );

  const migrationActive = $derived(
    Boolean(
      migration &&
        ['inspecting', 'inventory', 'copying', 'verifying', 'catching_up', 'switching'].includes(
          migration.phase
        )
    )
  );

  const migrationCompletedVisible = $derived(
    Boolean(
      migration &&
        migration.phase === 'completed' &&
        !migration.cleaned_up &&
        !cleanupDismissed &&
        (migration.can_cleanup || (migration.reclaimable_bytes ?? 0) > 0)
    )
  );

  const migrationPhaseLabel = $derived.by(() => {
    const m = migration;
    if (!m) return '';
    const dest = m.volume_label?.trim() || 'new location';
    switch (m.phase) {
      case 'inspecting':
        return `Checking ${dest}…`;
      case 'inventory':
        return 'Preparing file list…';
      case 'copying':
        return `Moving files to ${dest} · ${Math.round(m.percent)}%`;
      case 'verifying':
        return `Verifying every file on ${dest}…`;
      case 'catching_up':
        return 'Catching up recent captures…';
      case 'switching':
        return `Switching library to ${dest}…`;
      default:
        return '';
    }
  });

  function volumeIcon(kind: string): IconName {
    if (kind === 'network') return 'server';
    if (kind === 'cloud_sync') return 'globe';
    return 'hard-drive';
  }

  function volumeKindLabel(kind: string): string {
    if (kind === 'local') return 'This computer';
    if (kind === 'external') return 'External drive';
    if (kind === 'network') return 'Network drive';
    if (kind === 'cloud_sync') return 'Cloud folder';
    return kind;
  }

  function formatEta(sec?: number): string {
    if (!sec || sec <= 0 || !Number.isFinite(sec)) return '';
    if (sec < 60) return `~${Math.ceil(sec)}s left`;
    const m = Math.ceil(sec / 60);
    return `~${m}m left`;
  }

  async function refreshAll() {
    loadingVolumes = true;
    loadingBackup = true;
    try {
      const [vols, mig, bkp, hnd] = await Promise.all([
        listStorageVolumes().catch(() => [] as StorageVolume[]),
        getStorageMigration().catch(() => null),
        getBackupStatus().catch(() => null),
        getLibraryHandoffStatus().catch(() => null)
      ]);
      volumes = vols;
      if (mig) onMigrationChange?.(mig);
      if (hnd && hnd.phase && hnd.phase !== 'idle') {
        handoffState = hnd;
        onHandoffChange?.(hnd);
        if (
          ['inspecting', 'transferring_blobs', 'snapshotting', 'committing', 'retiring'].includes(
            hnd.phase
          )
        ) {
          handoffOpen = true;
          ensureHandoffPoll();
        } else if (hnd.phase === 'completed') {
          handoffOpen = true;
        }
      }
      if (bkp) {
        backupStatus = bkp;
        if (!backupDestPath && bkp.destination) {
          backupDestPath = bkp.destination;
          backupDestLabel = bkp.label || '';
        }
      }
    } finally {
      loadingVolumes = false;
      loadingBackup = false;
    }
  }

  onMount(() => {
    if (initialAction === 'restore') {
      restoreOpen = true;
    }
    void refreshAll();
  });

  $effect(() => {
    if (initialAction === 'restore') {
      restoreOpen = true;
    }
  });

  $effect(() => {
    if (liveBackupStatus) {
      backupStatus = liveBackupStatus;
      if (!editingBackupDest && liveBackupStatus.destination) {
        backupDestPath = liveBackupStatus.destination;
        backupDestLabel = liveBackupStatus.label || '';
      }
    }
  });

  async function handleInspectTarget(path: string, suggestedLabel?: string) {
    const clean = path.trim();
    if (!clean) return;
    customTargetPath = clean;
    if (suggestedLabel !== undefined) customVolumeLabel = suggestedLabel;
    inspectingTarget = true;
    inspectError = null;
    inspectResult = null;
    try {
      const res = await inspectStorageDestination(clean, 'storage');
      inspectResult = res;
      if (!res.ok || !res.writable) {
        inspectError = res.error || 'Selected folder is not writable';
      } else if (!customVolumeLabel && res.label) {
        customVolumeLabel = res.label;
      }
    } catch (err) {
      inspectError = err instanceof Error ? err.message : 'Could not inspect destination folder';
    } finally {
      inspectingTarget = false;
    }
  }

  async function handleBrowseStorageFolder() {
    const picked = await pickFolder('Choose library storage folder');
    if (picked) {
      await handleInspectTarget(picked);
    }
  }

  async function handleStartMigration() {
    if (!inspectResult || startingMigration) return;
    startingMigration = true;
    inspectError = null;
    cleanupDismissed = false;
    try {
      const state = await startStorageMigration(
        inspectResult.path,
        customVolumeLabel.trim() || inspectResult.label || undefined
      );
      onMigrationChange?.(state);
      changingLocation = false;
      inspectResult = null;
      onToast?.('Moving library files in the background…');
    } catch (err) {
      inspectError = err instanceof Error ? err.message : 'Could not start migration';
    } finally {
      startingMigration = false;
    }
  }

  async function handleCancelMigration() {
    if (cancellingMigration) return;
    cancellingMigration = true;
    try {
      const state = await cancelStorageMigration();
      onMigrationChange?.(state);
      onToast?.('Migration cancelled — original files untouched');
    } catch (err) {
      onToast?.(err instanceof Error ? err.message : 'Could not cancel migration');
    } finally {
      cancellingMigration = false;
    }
  }

  async function handleCleanupMigration() {
    if (cleaningUp) return;
    cleaningUp = true;
    try {
      const res = await cleanupStorageMigration();
      if (res.ok) {
        cleanupDismissed = true;
        const freshMig = await getStorageMigration().catch(() => null);
        if (freshMig) onMigrationChange?.(freshMig);
        await onRefreshStatus?.(true);
        onToast?.(`Freed ${formatBytes(res.freed_bytes)} on this computer`);
      } else {
        onToast?.(res.error || 'Could not remove old local copies yet');
      }
    } catch (err) {
      onToast?.(err instanceof Error ? err.message : 'Cleanup failed');
    } finally {
      cleaningUp = false;
    }
  }

  async function handleToggleAutoBackup() {
    if (!backupStatus || savingBackupConfig) return;
    if (!backupStatus.enabled && !backupStatus.destination) {
      editingBackupDest = true;
      return;
    }
    savingBackupConfig = true;
    backupError = null;
    try {
      backupStatus = await updateBackupConfig({
        destination: backupStatus.destination,
        label: backupStatus.label || undefined,
        enabled: !backupStatus.enabled,
        interval_hours: backupStatus.interval_hours || 24
      });
    } catch (err) {
      backupError = err instanceof Error ? err.message : 'Could not update backup setting';
    } finally {
      savingBackupConfig = false;
    }
  }

  async function handleSaveBackupDestination(path: string, label?: string) {
    const clean = path.trim();
    if (!clean || savingBackupConfig) return;
    savingBackupConfig = true;
    backupError = null;
    try {
      const next = await updateBackupConfig({
        destination: clean,
        label: label?.trim() || undefined,
        enabled: true,
        interval_hours: backupStatus?.interval_hours || 24
      });
      backupStatus = next;
      backupDestPath = next.destination;
      backupDestLabel = next.label || '';
      editingBackupDest = false;
      onToast?.('Backup location saved');
    } catch (err) {
      backupError = err instanceof Error ? err.message : 'Could not save backup location';
    } finally {
      savingBackupConfig = false;
    }
  }

  async function handleBrowseBackupFolder() {
    const picked = await pickFolder('Choose automatic backup folder');
    if (picked) {
      backupDestPath = picked;
      await handleSaveBackupDestination(picked);
    }
  }

  async function handleRunBackupNow() {
    if (runningBackup) return;
    if (!backupStatus?.destination) {
      editingBackupDest = true;
      return;
    }
    runningBackup = true;
    backupError = null;
    try {
      const res = await runBackupNow();
      backupStatus = res.status;
      if (!res.ok || res.error) {
        backupError = res.error || 'Backup failed';
      } else {
        onToast?.(`Backup complete · ${formatBytes(res.status.protected_bytes)} protected`);
      }
    } catch (err) {
      backupError = err instanceof Error ? err.message : 'Backup failed';
    } finally {
      runningBackup = false;
    }
  }

  async function handleInspectBackup(path: string) {
    const clean = path.trim();
    if (!clean) return;
    restorePath = clean;
    inspectingRestore = true;
    restoreError = null;
    restoreInspect = null;
    try {
      const res = await inspectBackup(clean);
      restoreInspect = res;
      if (!res.found) {
        restoreError = res.error || 'No wzyrm backup found in that folder';
      } else {
        selectedSnapshot = res.snapshots?.[0]?.filename || '';
      }
    } catch (err) {
      restoreError = err instanceof Error ? err.message : 'Could not inspect backup';
    } finally {
      inspectingRestore = false;
    }
  }

  async function handleBrowseRestoreFolder() {
    const picked = await pickFolder('Select wzyrm backup folder');
    if (picked) {
      await handleInspectBackup(picked);
    }
  }

  async function handleConfirmRestore() {
    if (!restoreInspect?.found || restoring) return;
    restoring = true;
    restoreError = null;
    try {
      const res = await restoreBackup({
        path: restorePath.trim(),
        snapshot: selectedSnapshot || undefined,
        copy_blobs: restoreCopyBlobs
      });
      if (!res.ok) {
        restoreError = res.error || 'Restore failed';
        return;
      }
      restoreOpen = false;
      restoreInspect = null;
      await onLibraryRestored?.();
      onToast?.(`Library restored (${res.restored_blobs} files verified)`);
    } catch (err) {
      restoreError = err instanceof Error ? err.message : 'Restore failed';
    } finally {
      restoring = false;
    }
  }
</script>

<div class="space-y-4" data-storage-backups-panel="true">
  <!-- 1. Library Location Overview -->
  <div
    data-storage-overview="true"
    class="rounded-lg border border-[var(--border-subtle)] p-3.5 space-y-3"
  >
    <div class="flex items-start justify-between gap-3">
      <div class="space-y-0.5 min-w-0">
        <div class="flex items-center gap-2 flex-wrap">
          <Icon name="hard-drive" size={14} class="text-[var(--ink-secondary)]" />
          <span class="text-[13px] font-medium text-[var(--ink-primary)]">
            {currentLocationName}
          </span>
          <span
            class={`inline-flex items-center gap-1 font-mono-meta text-[10.5px] px-1.5 py-0.2 rounded-sm ${
              storageAvailable
                ? 'bg-[var(--status-ok-soft)] text-[var(--status-ok)]'
                : 'bg-[var(--status-warn-soft)] text-[var(--status-warn)]'
            }`}
          >
            <span
              class={`w-1.5 h-1.5 rounded-full ${
                storageAvailable ? 'bg-[var(--status-ok)]' : 'bg-[var(--status-warn)]'
              }`}
            ></span>
            <span>{storageAvailable ? 'Available' : 'Unavailable'}</span>
          </span>
        </div>

        <p class="text-[11.5px] text-[var(--ink-muted)] leading-relaxed">
          {#if storageInfo?.volume_label}
            Your files are stored on {storageInfo.volume_label}.
          {:else}
            Your files are stored on this computer.
          {/if}
        </p>

        {#if storageInfo}
          <div class="font-mono-meta text-[11px] text-[var(--ink-secondary)] pt-0.5 tabular-nums">
            {formatBytes(storageInfo.total_bytes)} used
            {#if storageInfo.free_bytes && storageInfo.free_bytes > 0}
              · {formatBytes(storageInfo.free_bytes)} available
            {/if}
            {#if storageInfo.total_blobs > 0}
              · {storageInfo.total_blobs} {storageInfo.total_blobs === 1 ? 'file' : 'files'}
            {/if}
          </div>
        {/if}

        {#if offlineCachedBlobs > 0}
          <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] tabular-nums">
            {offlineCachedBlobs} {offlineCachedBlobs === 1 ? 'file' : 'files'} ({formatBytes(offlineCachedBytes)}) kept available offline
          </div>
        {/if}
      </div>

      <div class="flex items-center gap-1.5 shrink-0">
        {#if !storageAvailable && onReconnectStorage}
          <button
            type="button"
            disabled={reconnectingStorage}
            onclick={() => onReconnectStorage()}
            class="h-7 px-2.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium transition cursor-pointer disabled:opacity-50"
          >
            {reconnectingStorage ? 'Reconnecting…' : 'Reconnect'}
          </button>
        {/if}
        {#if !migrationActive}
          <button
            type="button"
            data-change-storage-btn="true"
            onclick={() => {
              changingLocation = !changingLocation;
              inspectResult = null;
              inspectError = null;
              if (changingLocation && volumes.length === 0) void refreshAll();
            }}
            class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] font-medium text-[var(--ink-primary)] transition cursor-pointer"
          >
            {changingLocation ? 'Close' : 'Change storage location'}
          </button>
        {/if}
      </div>
    </div>

    {#if !storageAvailable && storageInfo}
      <div class="px-2.5 py-2 rounded-md bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/30 text-[11.5px] text-[var(--status-warn)]">
        {storageInfo.volume_label || 'Storage volume'} is currently disconnected{storageInfo.offline_reason ? ` (${storageInfo.offline_reason})` : ''}.
        {#if (storageInfo.spooled_count ?? 0) > 0}
          {storageInfo.spooled_count} new {storageInfo.spooled_count === 1 ? 'file is' : 'files are'} safely saved locally and will sync automatically when it returns.
        {:else}
          New captures will save locally until it reconnects.
        {/if}
      </div>
    {/if}

    <!-- 2. Active Migration Progress / Completed Cleanup -->
    {#if migrationActive && migration}
      <div
        data-storage-migration="active"
        class="rounded-lg border border-[var(--accent-border)] bg-[var(--accent-soft)]/35 p-3 space-y-2"
      >
        <div class="flex items-center justify-between gap-2">
          <div class="text-xs font-medium text-[var(--ink-primary)]">{migrationPhaseLabel}</div>
          <button
            type="button"
            disabled={cancellingMigration}
            onclick={handleCancelMigration}
            class="h-6 px-2 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[11px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] cursor-pointer disabled:opacity-50"
          >
            {cancellingMigration ? 'Cancelling…' : 'Cancel'}
          </button>
        </div>

        <div class="w-full h-1.5 rounded-full bg-[var(--bg-subtle)] overflow-hidden">
          <div
            class="h-full bg-[var(--accent)] transition-[width] duration-200"
            style={`width: ${Math.max(4, Math.min(100, Math.round(migration.percent || 0)))}%`}
          ></div>
        </div>

        <div class="flex items-center justify-between font-mono-meta text-[10.5px] text-[var(--ink-muted)] tabular-nums">
          <span>
            {migration.files_done} / {migration.total_files} files · {formatBytes(migration.bytes_done)} / {formatBytes(migration.total_bytes)}
          </span>
          <span>{formatEta(migration.eta_seconds)}</span>
        </div>
      </div>
    {:else if migrationCompletedVisible && migration}
      <div
        data-migration-complete="true"
        class="rounded-lg border border-[var(--status-ok)]/30 bg-[var(--status-ok-soft)] p-3 space-y-2.5"
      >
        <div class="flex items-start gap-2">
          <Icon name="check-circle" size={14} class="text-[var(--status-ok)] mt-0.5" />
          <div class="min-w-0">
            <div class="text-xs font-semibold text-[var(--ink-primary)]">
              Your files are ready
            </div>
            <div class="text-[11.5px] text-[var(--ink-secondary)] mt-0.5">
              All {migration.total_files} {migration.total_files === 1 ? 'file' : 'files'} verified on {migration.volume_label || 'your new storage location'}.
            </div>
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          {#if migration.can_cleanup && (migration.reclaimable_bytes ?? 0) > 0}
            <button
              type="button"
              data-migration-cleanup-btn="true"
              disabled={cleaningUp}
              onclick={handleCleanupMigration}
              class="h-7 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium transition cursor-pointer disabled:opacity-50"
            >
              {cleaningUp
                ? 'Cleaning up…'
                : `Free up ${formatBytes(migration.reclaimable_bytes ?? 0)} on this computer`}
            </button>
          {/if}
          <button
            type="button"
            onclick={() => (cleanupDismissed = true)}
            class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[11.5px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer"
          >
            Keep local copies
          </button>
        </div>
      </div>
    {:else if migration?.phase === 'failed' && migration.error}
      <div class="rounded-lg border border-[var(--status-danger)]/30 bg-[var(--status-danger-soft)] p-2.5 text-[11.5px] text-[var(--status-danger)]">
        Migration paused: {migration.error}. Your original files were not touched.
      </div>
    {/if}

    <!-- 3. Change Storage Location Stepper -->
    {#if changingLocation}
      <div
        data-storage-volume-picker="true"
        use:restoreFocus
        use:escape={() => { if (inspectResult) inspectResult = null; else changingLocation = false; }}
        class="pt-3 border-t border-[var(--border-hairline)] space-y-3"
      >
        {#if !inspectResult || !inspectResult.ok || !inspectResult.writable}
          <div class="flex items-center justify-between gap-2">
            <span class="text-xs font-medium text-[var(--ink-primary)]">Choose a new destination</span>
            {#if inTauri}
              <button
                type="button"
                onclick={handleBrowseStorageFolder}
                class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] font-medium text-[var(--ink-primary)] inline-flex items-center gap-1 cursor-pointer"
              >
                <Icon name="folder-open" size={12} />
                <span>Browse for a folder…</span>
              </button>
            {/if}
          </div>

          {#if loadingVolumes && volumes.length === 0}
            <div class="text-[11.5px] text-[var(--ink-muted)] py-2">Scanning drives…</div>
          {:else if volumes.length > 0}
            <div class="space-y-1.5">
              {#each volumes as vol (vol.path)}
                <button
                  type="button"
                  disabled={vol.current || inspectingTarget}
                  onclick={() => handleInspectTarget(vol.path, vol.label)}
                  class={`w-full px-3 py-2 rounded-lg border text-left flex items-center justify-between gap-2 transition ${
                    vol.current
                      ? 'border-[var(--border-hairline)] bg-[var(--bg-subtle)]/55 opacity-75 cursor-default'
                      : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] hover:border-[var(--border-strong)] cursor-pointer'
                  }`}
                >
                  <div class="flex items-center gap-2.5 min-w-0">
                    <Icon name={volumeIcon(vol.kind)} size={14} class="text-[var(--ink-secondary)]" />
                    <div class="min-w-0">
                      <div class="text-xs font-medium text-[var(--ink-primary)] truncate flex items-center gap-1.5">
                        <span>{vol.label}</span>
                        {#if vol.current}
                          <span class="font-mono-meta text-[10px] px-1.5 py-0.2 rounded-sm bg-[var(--bg-subtle)] text-[var(--ink-muted)]">
                            Current location
                          </span>
                        {/if}
                        {#if vol.kind === 'cloud_sync'}
                          <span class="font-mono-meta text-[10px] px-1.5 py-0.2 rounded-sm bg-[var(--status-warn-soft)] text-[var(--status-warn)]">
                            Cloud folder
                          </span>
                        {/if}
                      </div>
                      <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">
                        {volumeKindLabel(vol.kind)} · {vol.path}
                      </div>
                    </div>
                  </div>

                  {#if vol.free_bytes > 0}
                    <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] shrink-0 tabular-nums">
                      {formatBytes(vol.free_bytes)} free
                    </span>
                  {/if}
                </button>
              {/each}
            </div>
          {/if}

          <form
            onsubmit={(e) => {
              e.preventDefault();
              void handleInspectTarget(customTargetPath);
            }}
            class="flex items-center gap-2"
          >
            <input
              type="text"
              data-storage-custom-path="true" use:autofocus={'select'}
              bind:value={customTargetPath}
              placeholder="/Volumes/Home NAS/wzyrm or folder path"
              class="flex-1 h-8 px-2.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] font-mono-meta text-[11px] text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none"
            />
            <button
              type="submit"
              disabled={!customTargetPath.trim() || inspectingTarget}
              class="h-8 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition cursor-pointer disabled:opacity-45 shrink-0"
            >
              {inspectingTarget ? 'Checking…' : 'Check folder'}
            </button>
          </form>

          {#if inspectError}
            <div class="p-2 rounded-md bg-[var(--status-danger-soft)] border border-[var(--status-danger)]/30 text-[11px] text-[var(--status-danger)]">
              {inspectError}
            </div>
          {/if}
        {:else}
          <div
            data-storage-inspect-card="true"
            class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 p-3 space-y-2.5"
          >
            <div class="flex items-start justify-between gap-2">
              <div class="min-w-0">
                <div class="text-xs font-semibold text-[var(--ink-primary)]">
                  Move library to {inspectResult.label || inspectResult.path}
                </div>
                <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate mt-0.5">
                  {inspectResult.path}
                </div>
              </div>
              <button
                type="button"
                onclick={() => {
                  inspectResult = null;
                  inspectError = null;
                }}
                class="text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer shrink-0"
              >
                Back
              </button>
            </div>

            <div class="text-[11.5px] text-[var(--ink-secondary)] leading-relaxed">
              <strong>{formatBytes(inspectResult.bytes_to_copy)}</strong> across <strong>{inspectResult.files_to_copy}</strong> {inspectResult.files_to_copy === 1 ? 'file' : 'files'} to copy
              {#if inspectResult.existing_blobs > 0}
                ({inspectResult.existing_blobs} already present and reused)
              {/if}
              {#if inspectResult.free_bytes > 0}
                · {formatBytes(inspectResult.free_bytes)} free on destination.
              {/if}
            </div>

            <div class="text-[11px] text-[var(--ink-muted)] leading-relaxed">
              You can keep using wzyrm while moving. Every file is verified before removing anything from this computer.
            </div>

            {#if inspectResult.warning}
              <div class="p-2 rounded-md bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/30 text-[11px] text-[var(--status-warn)]">
                {inspectResult.warning}
              </div>
            {/if}

            <label class="block space-y-1">
              <span class="text-[10.5px] text-[var(--ink-muted)]">Friendly drive name</span>
              <input
                type="text"
                data-storage-volume-label="true" use:autofocus={'select'}
                bind:value={customVolumeLabel}
                placeholder="Home NAS"
                class="w-full h-7 px-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] text-xs text-[var(--ink-primary)] outline-none focus:border-[var(--accent-border)]"
              />
            </label>

            {#if inspectError}
              <div class="p-2 rounded-md bg-[var(--status-danger-soft)] border border-[var(--status-danger)]/30 text-[11px] text-[var(--status-danger)]">
                {inspectError}
              </div>
            {/if}

            <div class="flex items-center justify-end gap-2 pt-0.5">
              <button
                type="button"
                onclick={() => (inspectResult = null)}
                class="h-7 px-2.5 rounded-md text-xs text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
              >
                Cancel
              </button>
              <button
                type="button"
                data-start-migration-btn="true"
                disabled={startingMigration}
                onclick={handleStartMigration}
                class="h-7 px-3.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition cursor-pointer disabled:opacity-50"
              >
                {startingMigration ? 'Starting…' : 'Start moving'}
              </button>
            </div>
          </div>
        {/if}
      </div>
    {/if}
  </div>

  <!-- 4. Automatic Backups & 1-Click Restore -->
  <div
    data-backups-section="true"
    class="rounded-lg border border-[var(--border-subtle)] p-3.5 space-y-3"
  >
    <div class="flex items-start justify-between gap-3">
      <div>
        <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">Automatic backups</div>
        <p class="text-[11px] text-[var(--ink-muted)] mt-0.5 leading-relaxed">
          Keeps consistent daily snapshots and verified copies of your files on a second drive or folder.
        </p>
      </div>
      <label class="inline-flex items-center gap-1.5 text-[11.5px] text-[var(--ink-secondary)] cursor-pointer shrink-0">
        <input
          type="checkbox"
          data-backup-auto-toggle="true"
          disabled={savingBackupConfig || loadingBackup}
          checked={Boolean(backupStatus?.enabled)}
          onchange={handleToggleAutoBackup}
          class="accent-[var(--accent)] cursor-pointer"
        />
        <span>Back up automatically</span>
      </label>
    </div>

    <div class="rounded-md border border-[var(--border-hairline)] bg-[var(--bg-subtle)]/45 px-3 py-2 flex items-center justify-between gap-2">
      <div class="min-w-0">
        <div class="text-[11px] text-[var(--ink-muted)]">Backup folder</div>
        <div class="font-mono-meta text-[11px] text-[var(--ink-primary)] truncate">
          {backupStatus?.destination || 'Not chosen yet'}
        </div>
      </div>
      <button
        type="button"
        onclick={() => (editingBackupDest = !editingBackupDest)}
        class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] font-medium text-[var(--ink-primary)] transition cursor-pointer shrink-0"
      >
        {editingBackupDest ? 'Cancel' : backupStatus?.destination ? 'Change' : 'Choose folder'}
      </button>
    </div>

    {#if editingBackupDest}
      <div use:restoreFocus use:escape={() => editingBackupDest = false} class="space-y-2 pt-1">
        {#if inTauri}
          <button
            type="button"
            onclick={handleBrowseBackupFolder}
            class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] font-medium text-[var(--ink-primary)] inline-flex items-center gap-1.5 cursor-pointer"
          >
            <Icon name="folder-open" size={12} />
            <span>Browse for a folder…</span>
          </button>
        {/if}
        <form
          onsubmit={(e) => {
            e.preventDefault();
            void handleSaveBackupDestination(backupDestPath, backupDestLabel);
          }}
          class="flex items-center gap-2"
        >
          <input
            type="text"
            data-backup-dest-input="true" use:autofocus={'select'}
            bind:value={backupDestPath}
            placeholder="/Volumes/Backup Drive/wzyrm-backups"
            class="flex-1 h-8 px-2.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] font-mono-meta text-[11px] text-[var(--ink-primary)] outline-none"
          />
          <button
            type="submit"
            disabled={!backupDestPath.trim() || savingBackupConfig}
            class="h-8 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium cursor-pointer disabled:opacity-45 shrink-0"
          >
            Save
          </button>
        </form>
      </div>
    {/if}

    {#if backupStatus?.same_volume_as_storage}
      <div class="px-2.5 py-2 rounded-md bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/30 text-[11px] text-[var(--status-warn)]">
        This backup folder is on the same drive as your library. Pick a separate drive or folder for protection against drive failure.
      </div>
    {/if}

    {#if backupStatus?.last_run_at}
      <div class="font-mono-meta text-[11px] text-[var(--ink-secondary)] tabular-nums">
        Last successful backup {formatRelativeDate(backupStatus.last_run_at)} · {formatBytes(backupStatus.protected_bytes)} protected ({backupStatus.protected_blobs} {backupStatus.protected_blobs === 1 ? 'file' : 'files'}, {backupStatus.snapshots_count} {backupStatus.snapshots_count === 1 ? 'snapshot' : 'snapshots'})
      </div>
    {:else if backupStatus?.destination}
      <div class="font-mono-meta text-[11px] text-[var(--ink-muted)]">
        Ready — no backup run yet.
      </div>
    {/if}

    {#if backupError}
      <div class="p-2 rounded-md bg-[var(--status-danger-soft)] border border-[var(--status-danger)]/30 text-[11px] text-[var(--status-danger)]">
        {backupError}
      </div>
    {/if}

    <div class="flex flex-wrap items-center gap-2">
      <button
        type="button"
        data-backup-run-btn="true"
        disabled={runningBackup || Boolean(backupStatus?.running)}
        onclick={handleRunBackupNow}
        class="h-7 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium transition cursor-pointer disabled:opacity-50"
      >
        {runningBackup || backupStatus?.running ? 'Backing up…' : 'Back up now'}
      </button>

      <button
        type="button"
        data-backup-restore-toggle="true"
        onclick={() => {
          restoreOpen = !restoreOpen;
          restoreError = null;
        }}
        class="h-7 px-3 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] font-medium text-[var(--ink-primary)] transition cursor-pointer"
      >
        {restoreOpen ? 'Close restore' : 'Restore a backup'}
      </button>
    </div>

    {#if restoreOpen}
      <div
        data-restore-panel="true"
        use:restoreFocus
        use:escape={() => { if (restoreInspect) restoreInspect = null; else restoreOpen = false; }}
        class="pt-3 border-t border-[var(--border-hairline)] space-y-2.5"
      >
        <div class="flex items-center justify-between gap-2">
          <span class="text-xs font-medium text-[var(--ink-primary)]">Restore from a backup folder</span>
          {#if inTauri}
            <button
              type="button"
              onclick={handleBrowseRestoreFolder}
              class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[11px] font-medium text-[var(--ink-primary)] inline-flex items-center gap-1 cursor-pointer"
            >
              <Icon name="folder-open" size={12} />
              <span>Browse…</span>
            </button>
          {/if}
        </div>

        {#if volumes.some((v) => v.has_backup)}
          <div class="flex flex-wrap gap-1.5">
            {#each volumes.filter((v) => v.has_backup) as vol (vol.path)}
              <button
                type="button"
                onclick={() => handleInspectBackup(vol.path)}
                class="px-2 py-1 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] text-[var(--ink-primary)] inline-flex items-center gap-1 cursor-pointer"
              >
                <Icon name="hard-drive" size={11} />
                <span>{vol.label}</span>
              </button>
            {/each}
          </div>
        {/if}

        <form
          onsubmit={(e) => {
            e.preventDefault();
            void handleInspectBackup(restorePath);
          }}
          class="flex items-center gap-2"
        >
          <input
            type="text"
            data-restore-path-input="true" use:autofocus={'select'}
            bind:value={restorePath}
            placeholder="Path to backup folder (e.g. /Volumes/Backup)"
            class="flex-1 h-8 px-2.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] font-mono-meta text-[11px] text-[var(--ink-primary)] outline-none"
          />
          <button
            type="submit"
            disabled={!restorePath.trim() || inspectingRestore}
            class="h-8 px-3 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] cursor-pointer disabled:opacity-45 shrink-0"
          >
            {inspectingRestore ? 'Checking…' : 'Inspect'}
          </button>
        </form>

        {#if restoreInspect?.found}
          <div
            data-restore-summary="true"
            class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 p-3 space-y-2.5"
          >
            <div class="text-xs font-medium text-[var(--ink-primary)]">
              Backup verified · {restoreInspect.blob_count} {restoreInspect.blob_count === 1 ? 'file' : 'files'} ({formatBytes(restoreInspect.total_bytes)})
            </div>
            {#if restoreInspect.library_id}
              <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)]">
                Library ID: {restoreInspect.library_id}
              </div>
            {/if}

            {#if restoreInspect.snapshots.length > 0}
              <label class="block space-y-1">
                <span class="text-[10.5px] text-[var(--ink-muted)]">Snapshot</span>
                <select
                  bind:value={selectedSnapshot}
                  class="w-full h-7 px-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] font-mono-meta text-[11px] text-[var(--ink-primary)] outline-none"
                >
                  {#each restoreInspect.snapshots as snap (snap.filename)}
                    <option value={snap.filename}>
                      {snap.filename} ({formatBytes(snap.size_bytes)})
                    </option>
                  {/each}
                </select>
              </label>
            {/if}

            <label class="flex items-center gap-2 text-[11.5px] text-[var(--ink-secondary)] cursor-pointer">
              <input type="checkbox" bind:checked={restoreCopyBlobs} class="accent-[var(--accent)]" />
              <span>Copy files into local storage</span>
            </label>

            <div class="flex items-center justify-end gap-2">
              <button
                type="button"
                onclick={() => (restoreInspect = null)}
                class="h-7 px-2.5 rounded-md text-xs text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
              >
                Cancel
              </button>
              <button
                type="button"
                data-confirm-restore-btn="true"
                disabled={restoring}
                onclick={handleConfirmRestore}
                class="h-7 px-3.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition cursor-pointer disabled:opacity-50"
              >
                {restoring ? 'Restoring…' : 'Restore library'}
              </button>
            </div>
          </div>
        {/if}

        {#if restoreError}
          <div class="p-2 rounded-md bg-[var(--status-danger-soft)] border border-[var(--status-danger)]/30 text-[11px] text-[var(--status-danger)]">
            {restoreError}
          </div>
        {/if}
      </div>
    {/if}
  </div>

  <!-- 5. Move wzyrm to another computer or NAS -->
  <div
    data-handoff-section="true"
    class="rounded-lg border border-[var(--border-subtle)] p-3.5 space-y-3"
  >
    <div class="flex items-start justify-between gap-3">
      <div class="min-w-0">
        <div class="flex items-center gap-1.5 text-[12.5px] font-medium text-[var(--ink-primary)]">
          <Icon name="server" size={13} class="text-[var(--ink-secondary)]" />
          <span>Move wzyrm to another computer or NAS</span>
        </div>
        <p class="text-[11px] text-[var(--ink-muted)] mt-0.5 leading-relaxed">
          Keep your library available 24/7 even when this computer is asleep. Existing files on that drive are reused in place without re-copying.
        </p>
      </div>
      {#if !handoffActive}
        <button
          type="button"
          data-handoff-toggle-btn="true"
          onclick={() => {
            handoffOpen = !handoffOpen;
            handoffError = null;
            if (handoffOpen && nearbyHubs.length === 0) {
              void scanNearbyForHandoff();
            }
          }}
          class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] font-medium text-[var(--ink-primary)] transition cursor-pointer shrink-0"
        >
          {handoffOpen ? 'Close' : 'Set up move'}
        </button>
      {/if}
    </div>

    {#if handoffActive && effectiveHandoff}
      <div
        data-handoff-progress="true"
        class="rounded-lg border border-[var(--accent-border)] bg-[var(--accent-soft)]/35 p-3 space-y-2"
      >
        <div class="text-xs font-medium text-[var(--ink-primary)]">{handoffPhaseLabel}</div>
        <div class="w-full h-1.5 rounded-full bg-[var(--bg-subtle)] overflow-hidden">
          <div
            class="h-full bg-[var(--accent)] transition-[width] duration-200"
            style={`width: ${Math.max(4, Math.min(100, Math.round(effectiveHandoff.percent || 0)))}%`}
          ></div>
        </div>
        <div class="flex items-center justify-between font-mono-meta text-[10.5px] text-[var(--ink-muted)] tabular-nums">
          <span>
            {effectiveHandoff.blobs_transferred} / {effectiveHandoff.missing_blobs || effectiveHandoff.total_blobs} files transferred
            {#if effectiveHandoff.existing_blobs > 0}
              · {effectiveHandoff.existing_blobs} reused in place
            {/if}
          </span>
          {#if effectiveHandoff.bytes_to_transfer > 0}
            <span>{formatBytes(effectiveHandoff.bytes_transferred)} / {formatBytes(effectiveHandoff.bytes_to_transfer)}</span>
          {/if}
        </div>
      </div>
    {:else if handoffCompleted && effectiveHandoff}
      <div
        data-handoff-complete="true"
        class="rounded-lg border border-[var(--status-ok)]/30 bg-[var(--status-ok-soft)] p-3 space-y-2.5"
      >
        <div class="flex items-start gap-2">
          <Icon name="check-circle" size={14} class="text-[var(--status-ok)] mt-0.5 shrink-0" />
          <div class="min-w-0">
            <div class="text-xs font-semibold text-[var(--ink-primary)]">
              Library moved to {handoffTargetDisplay}
            </div>
            <div class="text-[11.5px] text-[var(--ink-secondary)] mt-0.5">
              {#if effectiveHandoff.existing_blobs > 0 && effectiveHandoff.missing_blobs === 0}
                All {effectiveHandoff.existing_blobs.toLocaleString()} {effectiveHandoff.existing_blobs === 1 ? 'file' : 'files'} verified in place — 0 bytes re-copied.
              {:else if effectiveHandoff.existing_blobs > 0}
                {effectiveHandoff.existing_blobs.toLocaleString()} reused in place · {effectiveHandoff.blobs_transferred.toLocaleString()} transferred and verified.
              {:else}
                {effectiveHandoff.total_blobs.toLocaleString()} {effectiveHandoff.total_blobs === 1 ? 'file' : 'files'} transferred and verified.
              {/if}
              All paired devices and settings carried over.
            </div>
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          {#if onSwitchToHub && effectiveHandoff.target_url}
            <button
              type="button"
              data-handoff-switch-btn="true"
              disabled={switchingHub}
              onclick={handleSwitchToMovedHub}
              class="h-7 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium transition cursor-pointer disabled:opacity-50"
            >
              {switchingHub ? 'Switching…' : `Switch to ${handoffTargetDisplay} now`}
            </button>
          {/if}
          <button
            type="button"
            onclick={() => {
              handoffState = null;
              handoffInspect = null;
              handoffOpen = false;
              onHandoffChange?.(null);
            }}
            class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[11.5px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition cursor-pointer"
          >
            Dismiss
          </button>
        </div>
      </div>
    {:else if effectiveHandoff?.phase === 'failed' && effectiveHandoff.error}
      <div class="rounded-lg border border-[var(--status-danger)]/30 bg-[var(--status-danger-soft)] p-2.5 text-[11.5px] text-[var(--status-danger)]">
        Library move paused: {effectiveHandoff.error}. Your local library is still active.
      </div>
    {/if}

    {#if handoffOpen && !handoffActive && !handoffCompleted}
      <div
        data-handoff-wizard="true"
        use:restoreFocus
        use:escape={() => { if (handoffInspect) handoffInspect = null; else handoffOpen = false; }}
        class="pt-3 border-t border-[var(--border-hairline)] space-y-3"
      >
        {#if !handoffInspect || !handoffInspect.ok}
          <!-- Step 1a: Compact NAS Docker quick start -->
          <div class="rounded-md border border-[var(--border-hairline)] bg-[var(--bg-subtle)]/45 p-2.5 space-y-1.5">
            <div class="flex items-center justify-between gap-2">
              <span class="text-[11px] font-medium text-[var(--ink-secondary)]">
                Running on a NAS? Start wzyrm with Docker:
              </span>
              <button
                type="button"
                onclick={copyDockerSnippet}
                class="h-6 px-2 rounded-sm border border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[10.5px] text-[var(--ink-primary)] inline-flex items-center gap-1 cursor-pointer shrink-0"
              >
                <Icon name={copiedDocker ? 'check' : 'copy'} size={10} />
                <span>{copiedDocker ? 'Copied' : 'Copy'}</span>
              </button>
            </div>
            <pre class="font-mono-meta text-[10.5px] leading-relaxed text-[var(--ink-primary)] bg-[var(--bg-canvas)] border border-[var(--border-hairline)] rounded-sm p-2 overflow-x-auto select-all">{DOCKER_SNIPPET}</pre>
          </div>

          <!-- Step 1b: Nearby NAS & Hubs -->
          <div class="space-y-1.5">
            <div class="flex items-center justify-between gap-2">
              <span class="text-[11.5px] font-medium text-[var(--ink-primary)]">Nearby hubs on this Wi-Fi</span>
              <button
                type="button"
                disabled={scanningNearby}
                onclick={() => void scanNearbyForHandoff()}
                class="text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] inline-flex items-center gap-1 cursor-pointer disabled:opacity-50"
              >
                <Icon name="refresh" size={11} />
                <span>{scanningNearby ? 'Scanning…' : 'Scan nearby'}</span>
              </button>
            </div>

            {#if nearbyHubs.length > 0}
              <div class="space-y-1.5">
                {#each nearbyHubs as hub (hub.url)}
                  <button
                    type="button"
                    data-handoff-nearby-hub={hub.url}
                    disabled={inspectingHandoff}
                    onclick={() => void handleInspectHandoff(hub.url)}
                    class="w-full px-3 py-2 rounded-lg border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-left flex items-center justify-between gap-2 transition cursor-pointer"
                  >
                    <div class="flex items-center gap-2 min-w-0">
                      <Icon name={hub.role === 'nas' ? 'server' : 'laptop'} size={14} class="text-[var(--ink-secondary)] shrink-0" />
                      <div class="min-w-0">
                        <div class="text-xs font-medium text-[var(--ink-primary)] truncate flex items-center gap-1.5">
                          <span>{hub.name}</span>
                          {#if hub.role === 'nas'}
                            <span class="font-mono-meta text-[10px] px-1.5 py-0.2 rounded-sm bg-[var(--accent-soft)] text-[var(--accent)]">
                              NAS
                            </span>
                          {/if}
                        </div>
                        <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">{hub.url}</div>
                      </div>
                    </div>
                    <span class="text-[11px] font-medium text-[var(--accent)] shrink-0">Inspect</span>
                  </button>
                {/each}
              </div>
            {:else if !scanningNearby}
              <div class="text-[11px] text-[var(--ink-muted)]">
                No nearby hubs detected automatically — enter your NAS or server address below.
              </div>
            {/if}
          </div>

          <!-- Step 1c: Manual NAS URL & optional token -->
          <form
            onsubmit={(e) => {
              e.preventDefault();
              void handleInspectHandoff();
            }}
            class="space-y-2"
          >
            <div class="flex items-center gap-2">
              <input
                type="text"
                data-handoff-url-input="true" use:autofocus={'select'}
                bind:value={handoffUrl}
                placeholder="http://home-nas.local:7433 or https://nas.tailnet.ts.net"
                class="flex-1 h-8 px-2.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] font-mono-meta text-[11px] text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none"
              />
              <button
                type="submit"
                data-handoff-inspect-btn="true"
                disabled={!handoffUrl.trim() || inspectingHandoff}
                class="h-8 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition cursor-pointer disabled:opacity-45 shrink-0"
              >
                {inspectingHandoff ? 'Checking…' : 'Inspect'}
              </button>
            </div>

            {#if showHandoffToken}
              <input
                type="password"
                data-handoff-token-input="true" use:autofocus={'select'}
                bind:value={handoffToken}
                placeholder="Destination owner token (optional if destination is open)"
                class="w-full h-8 px-2.5 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] font-mono-meta text-[11px] text-[var(--ink-primary)] outline-none"
              />
            {:else}
              <button
                type="button"
                onclick={() => (showHandoffToken = true)}
                class="text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
              >
                + Destination access token (optional)
              </button>
            {/if}
          </form>

          {#if handoffError}
            <div class="p-2 rounded-md bg-[var(--status-danger-soft)] border border-[var(--status-danger)]/30 text-[11px] text-[var(--status-danger)]">
              {handoffError}
            </div>
          {/if}
        {:else}
          <!-- Step 2: Inspect Summary Card -->
          <div
            data-handoff-inspect-card="true"
            class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 p-3 space-y-2.5"
          >
            <div class="flex items-start justify-between gap-2">
              <div class="min-w-0">
                <div class="text-xs font-semibold text-[var(--ink-primary)] flex items-center gap-1.5">
                  <span>Move library to {handoffTargetDisplay}</span>
                  {#if handoffInspect.target_role === 'nas'}
                    <span class="font-mono-meta text-[10px] px-1.5 py-0.2 rounded-sm bg-[var(--accent-soft)] text-[var(--accent)]">
                      NAS
                    </span>
                  {/if}
                </div>
                <div class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate mt-0.5">
                  {handoffInspect.target_url}
                </div>
              </div>
              <button
                type="button"
                onclick={() => {
                  handoffInspect = null;
                  handoffError = null;
                }}
                class="text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer shrink-0"
              >
                Back
              </button>
            </div>

            <div class="text-[11.5px] text-[var(--ink-secondary)] leading-relaxed" data-handoff-reuse-summary="true">
              {#if handoffInspect.existing_blobs > 0 && handoffInspect.missing_blobs === 0}
                <strong>{handoffInspect.existing_blobs.toLocaleString()} {handoffInspect.existing_blobs === 1 ? 'file' : 'files'} already on {handoffTargetDisplay}</strong> — <strong>0 bytes</strong> to re-copy
              {:else if handoffInspect.existing_blobs > 0}
                <strong>{handoffInspect.existing_blobs.toLocaleString()} already on {handoffTargetDisplay}</strong> · <strong>{handoffInspect.missing_blobs.toLocaleString()} {handoffInspect.missing_blobs === 1 ? 'file' : 'files'} ({formatBytes(handoffInspect.bytes_to_transfer)})</strong> to transfer
              {:else}
                <strong>{handoffInspect.missing_blobs.toLocaleString()} {handoffInspect.missing_blobs === 1 ? 'file' : 'files'} ({formatBytes(handoffInspect.bytes_to_transfer)})</strong> to transfer
              {/if}
              {#if handoffInspect.free_bytes > 0}
                · {formatBytes(handoffInspect.free_bytes)} free.
              {/if}
            </div>

            <div class="text-[11px] text-[var(--ink-muted)] leading-relaxed">
              Channels, tags, pins, preferences, and paired devices move automatically. Every transferred file is SHA-256 verified before switching.
            </div>

            {#if handoffInspect.warning}
              <div class="p-2 rounded-md bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/30 text-[11px] text-[var(--status-warn)]">
                {handoffInspect.warning}
              </div>
            {:else if (handoffInspect.target_item_count ?? 0) > 0}
              <div class="p-2 rounded-md bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/30 text-[11px] text-[var(--status-warn)]">
                Destination already has {handoffInspect.target_item_count} {handoffInspect.target_item_count === 1 ? 'item' : 'items'}. A safety backup of its current database will be kept automatically before replacing.
              </div>
            {/if}

            <label class="flex items-center gap-2 text-[11.5px] text-[var(--ink-secondary)] cursor-pointer">
              <input
                type="checkbox"
                bind:checked={handoffRetireSource}
                class="accent-[var(--accent)]"
              />
              <span>Retire this computer as host after moving (prevents split-brain edits)</span>
            </label>

            {#if handoffError}
              <div class="p-2 rounded-md bg-[var(--status-danger-soft)] border border-[var(--status-danger)]/30 text-[11px] text-[var(--status-danger)]">
                {handoffError}
              </div>
            {/if}

            <div class="flex items-center justify-end gap-2 pt-0.5">
              <button
                type="button"
                onclick={() => (handoffInspect = null)}
                class="h-7 px-2.5 rounded-md text-xs text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
              >
                Cancel
              </button>
              <button
                type="button"
                data-handoff-start-btn="true"
                disabled={startingHandoff}
                onclick={handleStartHandoff}
                class="h-7 px-3.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition cursor-pointer disabled:opacity-50"
              >
                {startingHandoff ? 'Starting…' : 'Move my library here'}
              </button>
            </div>
          </div>
        {/if}
      </div>
    {/if}
  </div>
</div>
