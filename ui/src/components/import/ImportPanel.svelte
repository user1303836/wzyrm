<script lang="ts">
  import { onMount } from 'svelte';
  import { HttpError } from '../../lib/api';
  import {
    cancelImportBatch,
    computeBatchProgressPercent,
    deleteImportBatch,
    formatImportError,
    formatPreservedChannelsNote,
    formatRollbackSummary,
    isActiveImportStatus,
    isDraftImportStatus,
    listImportBatches,
    pauseImportBatch,
    resumeImportBatch,
    rollbackImportBatch,
    type ImportBatch
  } from '../../lib/discordImport';
  import { formatBytes, formatRelativeDate, formatTimeExact } from '../../lib/format';
  import Icon from '../Icon.svelte';
  import ProgressFill from '../ProgressFill.svelte';

  let {
    activeImport = null,
    onStartDiscordImport,
    onOpenBatch,
    onJumpChannel,
    onBatchUpdated,
    onToast
  }: {
    activeImport?: ImportBatch | null;
    onStartDiscordImport: () => void;
    onOpenBatch: (batch: ImportBatch) => void;
    onJumpChannel?: (slug: string) => void;
    onBatchUpdated?: (batch: ImportBatch | null) => void;
    onToast?: (msg: string) => void;
  } = $props();

  let batches = $state<ImportBatch[]>([]);
  let loading = $state(true);
  let loadError = $state<string | null>(null);
  let busyBatchId = $state<string | null>(null);
  let confirmUndoId = $state<string | null>(null);
  let abortCtrl: AbortController | null = null;

  async function refreshBatches() {
    abortCtrl?.abort();
    const ctrl = new AbortController();
    abortCtrl = ctrl;
    loading = true;
    loadError = null;
    try {
      const list = await listImportBatches(ctrl.signal);
      if (ctrl.signal.aborted) return;
      batches = list;
    } catch (err) {
      if (ctrl.signal.aborted) return;
      loadError = formatImportError(err, 'Could not load import history.');
    } finally {
      if (abortCtrl === ctrl) abortCtrl = null;
      loading = false;
    }
  }

  onMount(() => {
    void refreshBatches();
    return () => {
      abortCtrl?.abort();
      abortCtrl = null;
    };
  });

  // Merge live WS batch updates into the local list cleanly.
  $effect(() => {
    if (!activeImport) return;
    const idx = batches.findIndex((b) => b.id === activeImport.id);
    if (idx >= 0) {
      if (batches[idx] !== activeImport) {
        batches = batches.map((b) => (b.id === activeImport.id ? activeImport : b));
      }
    } else {
      batches = [activeImport, ...batches];
    }
  });

  const liveActive = $derived.by(() => {
    if (activeImport && isActiveImportStatus(activeImport.status)) return activeImport;
    return batches.find((b) => isActiveImportStatus(b.status)) ?? null;
  });

  const pastBatches = $derived(batches.filter((b) => !liveActive || b.id !== liveActive.id));

  function statusMeta(status: ImportBatch['status']): { label: string; cls: string } {
    switch (status) {
      case 'running':
        return { label: 'Importing', cls: 'bg-[var(--accent-soft)] text-[var(--accent)]' };
      case 'rate_limited':
        return { label: 'Rate limited', cls: 'bg-[var(--status-warn-soft)] text-[var(--status-warn-ink)]' };
      case 'paused':
        return { label: 'Paused', cls: 'bg-[var(--status-warn-soft)] text-[var(--status-warn-ink)]' };
      case 'completed':
        return { label: 'Completed', cls: 'bg-[var(--status-ok-soft)] text-[var(--status-ok-ink)]' };
      case 'partial':
        return { label: 'Partial', cls: 'bg-[var(--status-warn-soft)] text-[var(--status-warn-ink)]' };
      case 'failed':
        return { label: 'Failed', cls: 'bg-[var(--status-danger-soft)] text-[var(--status-danger-ink)]' };
      case 'cancelled':
        return { label: 'Cancelled', cls: 'bg-[var(--bg-subtle)] text-[var(--ink-muted)]' };
      case 'rolling_back':
        return { label: 'Undoing', cls: 'bg-[var(--status-warn-soft)] text-[var(--status-warn-ink)]' };
      case 'rolled_back':
        return { label: 'Undone', cls: 'bg-[var(--bg-subtle)] text-[var(--ink-muted)]' };
      case 'staging':
      case 'previewing':
        return { label: 'Preview', cls: 'bg-[var(--bg-subtle)] text-[var(--ink-muted)]' };
      default:
        return { label: 'Draft', cls: 'bg-[var(--bg-subtle)] text-[var(--ink-muted)]' };
    }
  }

  function statsLine(batch: ImportBatch): string {
    const s = batch.stats;
    const parts: string[] = [];
    parts.push(`${(s?.imported_items ?? 0).toLocaleString()} ${s?.imported_items === 1 ? 'item' : 'items'}`);
    if ((s?.imported_attachments ?? 0) > 0) {
      parts.push(`${s.imported_attachments.toLocaleString()} ${s.imported_attachments === 1 ? 'file' : 'files'}`);
    }
    if ((s?.imported_bytes ?? 0) > 0) {
      parts.push(formatBytes(s.imported_bytes));
    }
    return parts.join(' · ');
  }

  function modeLabel(mode: ImportBatch['mode']): string {
    if (mode === 'archive_json') return 'Archive';
    if (mode === 'api_user') return 'Direct session';
    return 'Bot';
  }

  async function handlePause(batch: ImportBatch) {
    if (busyBatchId) return;
    busyBatchId = batch.id;
    try {
      const updated = await pauseImportBatch(batch.id);
      batches = batches.map((b) => (b.id === updated.id ? updated : b));
      onBatchUpdated?.(updated);
    } catch (err) {
      onToast?.(formatImportError(err, 'Could not pause import'));
      if (err instanceof HttpError && err.status === 409) void refreshBatches();
    } finally {
      busyBatchId = null;
    }
  }

  async function handleResume(batch: ImportBatch) {
    if (batch.needs_reauth && batch.mode !== 'archive_json') {
      onOpenBatch(batch);
      return;
    }
    if (busyBatchId) return;
    busyBatchId = batch.id;
    try {
      const updated = await resumeImportBatch(batch.id);
      batches = batches.map((b) => (b.id === updated.id ? updated : b));
      onBatchUpdated?.(updated);
    } catch (err) {
      const needsReauthErr =
        err instanceof HttpError &&
        (err.status === 401 ||
          err.data?.error === 'session_required' ||
          /session|token|auth/i.test(err.message));
      if (needsReauthErr) {
        onOpenBatch(batch);
        onToast?.('Open progress to re-authenticate and resume');
      } else {
        onToast?.(formatImportError(err, 'Could not resume import'));
        void refreshBatches();
      }
    } finally {
      busyBatchId = null;
    }
  }

  async function handleCancel(batch: ImportBatch) {
    if (busyBatchId) return;
    busyBatchId = batch.id;
    try {
      const updated = await cancelImportBatch(batch.id);
      batches = batches.map((b) => (b.id === updated.id ? updated : b));
      onBatchUpdated?.(updated);
    } catch (err) {
      onToast?.(formatImportError(err, 'Could not cancel import'));
      if (err instanceof HttpError && err.status === 409) void refreshBatches();
    } finally {
      busyBatchId = null;
    }
  }

  async function handleUndo(batch: ImportBatch) {
    if (busyBatchId) return;
    busyBatchId = batch.id;
    confirmUndoId = null;
    try {
      const updated = await rollbackImportBatch(batch.id);
      batches = batches.map((b) => (b.id === updated.id ? updated : b));
      onBatchUpdated?.(updated);
      onToast?.(formatRollbackSummary(updated));
    } catch (err) {
      onToast?.(formatImportError(err, 'Could not undo import'));
      if (err instanceof HttpError && err.status === 409) void refreshBatches();
    } finally {
      busyBatchId = null;
    }
  }

  async function handleDeleteDraft(batch: ImportBatch) {
    if (busyBatchId) return;
    busyBatchId = batch.id;
    try {
      await deleteImportBatch(batch.id);
      batches = batches.filter((b) => b.id !== batch.id);
    } catch (err) {
      onToast?.(formatImportError(err, 'Could not remove draft'));
    } finally {
      busyBatchId = null;
    }
  }
</script>

<div class="space-y-5">
  {#if liveActive}
    {@const pct = computeBatchProgressPercent(liveActive)}
    {@const meta = statusMeta(liveActive.status)}
    <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/55 p-3.5 space-y-2.5">
      <div class="flex items-start justify-between gap-3">
        <div class="min-w-0 space-y-0.5">
          <div class="flex items-center gap-2 min-w-0">
            <span class="text-[12.5px] font-medium text-[var(--ink-primary)] truncate">
              {liveActive.label || 'Discord import'}
            </span>
            <span class={`inline-flex items-center gap-1 px-1.5 py-0.5 rounded-sm font-mono-meta text-[10px] shrink-0 ${meta.cls}`}>
              {meta.label}
            </span>
          </div>
          <div class="font-mono-meta text-[11px] text-[var(--ink-secondary)] tabular-nums">
            {statsLine(liveActive)}{liveActive.stats?.current_channel_name ? ` · #${liveActive.stats.current_channel_name}` : ''}
          </div>
        </div>
        <span class="font-mono-meta text-[11.5px] font-medium text-[var(--ink-primary)] tabular-nums shrink-0">
          {pct}%
        </span>
      </div>

      <div class="h-1.5 rounded-full bg-[var(--bg-selected)] overflow-hidden">
        <ProgressFill percent={pct} minimum={liveActive.status === 'running' ? 4 : 0} />
      </div>

      <div class="flex flex-wrap items-center gap-2 pt-0.5">
        <button
          type="button"
          onclick={() => onOpenBatch(liveActive)}
          class="h-7 px-2.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium transition-colors duration-100 cursor-pointer"
        >
          Open progress
        </button>
        {#if liveActive.status === 'running' || liveActive.status === 'rate_limited'}
          <button
            type="button"
            disabled={busyBatchId === liveActive.id}
            onclick={() => void handlePause(liveActive)}
            class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] font-medium text-[var(--ink-primary)] transition-colors duration-100 cursor-pointer disabled:opacity-50"
          >
            Pause
          </button>
        {:else if liveActive.status === 'paused'}
          <button
            type="button"
            disabled={busyBatchId === liveActive.id}
            onclick={() => void handleResume(liveActive)}
            class="h-7 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11.5px] font-medium text-[var(--ink-primary)] transition-colors duration-100 cursor-pointer disabled:opacity-50"
          >
            {liveActive.needs_reauth ? 'Re-auth & resume' : 'Resume'}
          </button>
        {/if}
        <button
          type="button"
          disabled={busyBatchId === liveActive.id}
          onclick={() => void handleCancel(liveActive)}
          class="h-7 px-2 rounded-md text-[11.5px] text-[var(--ink-muted)] hover:text-[var(--status-danger-ink)] hover:bg-[var(--status-danger-soft)] transition-colors duration-100 cursor-pointer disabled:opacity-50"
        >
          Cancel
        </button>
      </div>
    </div>
  {/if}

  <!-- Launcher row -->
  <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-4 py-3 border-y border-[var(--border-hairline)]">
    <div class="flex items-start gap-2.5 min-w-0">
      <div class="w-8 h-8 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] flex items-center justify-center text-[var(--ink-secondary)] shrink-0 mt-0.5">
        <Icon name="download" size={15} />
      </div>
      <div class="min-w-0">
        <div class="text-[13px] font-medium text-[var(--ink-primary)]">Import from Discord</div>
        <p class="text-[11.5px] text-[var(--ink-muted)] leading-relaxed mt-0.5">
          Bring channels, threads, links, and media from a Discord server or offline export into your library. Preview and filter before importing, with one-click undo.
        </p>
      </div>
    </div>
    <button
      type="button"
      onclick={onStartDiscordImport}
      class="h-11 sm:h-8 px-3 justify-center rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer shrink-0"
    >
      <Icon name="download" size={13} />
      <span>Start Discord import</span>
    </button>
  </div>

  <!-- Past import batches -->
  <div class="space-y-2">
    <div class="flex items-center justify-between gap-2">
      <span class="text-[12px] font-medium text-[var(--ink-primary)]">Past Imports</span>
      <button
        type="button"
        disabled={loading}
        onclick={() => void refreshBatches()}
        class="inline-flex items-center gap-1 px-2 py-1 rounded-md text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition-colors duration-100 cursor-pointer disabled:opacity-50"
      >
        <Icon name="refresh" size={12} />
        <span>Refresh</span>
      </button>
    </div>

    {#if loadError}
      <div role="alert" class="p-2.5 rounded-lg bg-[var(--status-danger-soft)] text-[11.5px] text-[var(--status-danger-ink)] flex items-center justify-between gap-2">
        <span>{loadError}</span>
        <button type="button" onclick={() => void refreshBatches()} class="underline cursor-pointer shrink-0">Retry</button>
      </div>
    {:else if loading && batches.length === 0}
      <div class="py-4 text-[11.5px] text-[var(--ink-muted)]">Loading import history…</div>
    {:else if pastBatches.length === 0}
      <div class="py-4 text-[11.5px] text-[var(--ink-muted)] border-t border-[var(--border-hairline)]">
        No past imports yet. Imported batches appear here with stats and undo controls.
      </div>
    {:else}
      <div class="border-t border-[var(--border-hairline)] divide-y divide-[var(--border-hairline)]">
        {#each pastBatches as batch (batch.id)}
          {@const meta = statusMeta(batch.status)}
          {@const targetSlug = batch.stats?.target_channel_slug || batch.mapping?.target_channel_slug || ''}
          {@const canUndo =
            batch.can_rollback !== false &&
            (batch.status === 'completed' || batch.status === 'partial' || batch.status === 'cancelled' || batch.status === 'failed') &&
            (batch.stats?.imported_items ?? 0) > 0}
          {@const preservedNote = batch.status === 'rolled_back' ? formatPreservedChannelsNote(batch.rollback) : ''}
          <div class="py-2.5 flex flex-col gap-2">
            <div class="flex items-center justify-between gap-3">
              <div class="min-w-0">
                <div class="flex items-center gap-2 min-w-0">
                  <span class="text-[12.5px] font-medium text-[var(--ink-primary)] truncate">
                    {batch.label || 'Discord import'}
                  </span>
                  <span class={`px-1.5 py-0.5 rounded-sm font-mono-meta text-[10px] shrink-0 ${meta.cls}`}>
                    {meta.label}
                  </span>
                  <span class="font-mono-meta text-[10px] text-[var(--ink-muted)] shrink-0">
                    {modeLabel(batch.mode)}
                  </span>
                </div>
                <div class="font-mono-meta text-[11px] text-[var(--ink-muted)] tabular-nums mt-0.5 flex flex-wrap items-center gap-x-2">
                  <span>{statsLine(batch)}</span>
                  <span aria-hidden="true">·</span>
                  <time datetime={batch.updated_at} title={formatTimeExact(batch.updated_at)}>
                    {formatRelativeDate(batch.updated_at)}
                  </time>
                </div>
                {#if preservedNote}
                  <div class="text-[11px] text-[var(--ink-secondary)] mt-0.5">{preservedNote}</div>
                {/if}
              </div>

              <div class="flex items-center gap-1.5 shrink-0">
                {#if batch.status === 'paused' || batch.status === 'failed'}
                  <button
                    type="button"
                    disabled={busyBatchId === batch.id}
                    onclick={() => onOpenBatch(batch)}
                    class="h-7 px-2 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] font-medium text-[var(--ink-primary)] transition-colors duration-100 cursor-pointer disabled:opacity-50"
                  >
                    {batch.status === 'failed' ? 'Retry' : 'Resume'}
                  </button>
                {/if}
                {#if targetSlug && onJumpChannel && batch.status !== 'rolled_back'}
                  <button
                    type="button"
                    onclick={() => onJumpChannel(targetSlug)}
                    class="h-7 px-2 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition-colors duration-100 cursor-pointer"
                  >
                    Jump
                  </button>
                {/if}
                {#if canUndo}
                  <button
                    type="button"
                    disabled={busyBatchId === batch.id}
                    onclick={() => (confirmUndoId = confirmUndoId === batch.id ? null : batch.id)}
                    class="h-7 px-2 rounded-md text-[11px] font-medium text-[var(--ink-secondary)] hover:text-[var(--status-danger-ink)] hover:bg-[var(--status-danger-soft)] inline-flex items-center gap-1 transition-colors duration-100 cursor-pointer disabled:opacity-50"
                  >
                    <Icon name="rotate-ccw" size={12} />
                    <span>Undo</span>
                  </button>
                {:else if isDraftImportStatus(batch.status)}
                  <button
                    type="button"
                    disabled={busyBatchId === batch.id}
                    onclick={() => void handleDeleteDraft(batch)}
                    class="h-7 px-2 rounded-md text-[11px] text-[var(--ink-muted)] hover:text-[var(--status-danger-ink)] hover:bg-[var(--status-danger-soft)] transition-colors duration-100 cursor-pointer disabled:opacity-50"
                  >
                    Remove
                  </button>
                {/if}
              </div>
            </div>

            {#if confirmUndoId === batch.id}
              <div class="px-3 py-2 rounded-lg bg-[var(--status-danger-soft)] flex items-center justify-between gap-3">
                <span class="text-[11.5px] text-[var(--status-danger-ink)]">
                  Remove all {(batch.stats?.imported_items ?? 0).toLocaleString()} imported items and empty channels created by this batch?
                </span>
                <div class="flex items-center gap-1.5 shrink-0">
                  <button
                    type="button"
                    onclick={() => (confirmUndoId = null)}
                    class="h-6 px-2 rounded-md text-[11px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] cursor-pointer"
                  >
                    Cancel
                  </button>
                  <button
                    type="button"
                    disabled={busyBatchId === batch.id}
                    onclick={() => void handleUndo(batch)}
                    class="h-6 px-2.5 rounded-md danger-action text-[11px] font-medium cursor-pointer disabled:opacity-50"
                  >
                    {busyBatchId === batch.id ? 'Undoing…' : 'Confirm undo'}
                  </button>
                </div>
              </div>
            {/if}
          </div>
        {/each}
      </div>
    {/if}
  </div>
</div>
