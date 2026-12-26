<script lang="ts">
  import { onDestroy } from 'svelte';
  import {
    computeBatchProgressPercent,
    formatCountdownSeconds,
    formatPreservedChannelsNote,
    isActiveImportStatus,
    isTerminalImportStatus
  } from '../../lib/discordImport';
  import type { DiscordImportState } from '../../lib/discordImportState.svelte';
  import { formatBytes } from '../../lib/format';
  import Icon from '../Icon.svelte';
  import ProgressFill from '../ProgressFill.svelte';

  let {
    state: imp,
    onRunInBackground,
    onJumpChannel,
    onDone
  }: {
    state: DiscordImportState;
    onRunInBackground: () => void;
    onJumpChannel?: (slug: string) => void;
    onDone: () => void;
  } = $props();

  let reauthToken = $state('');
  let confirmUndo = $state(false);
  let nowMs = $state(Date.now());
  let tickTimer: ReturnType<typeof setInterval> | null = null;

  const batch = $derived(imp.batch);
  const stats = $derived(batch?.stats);
  const pct = $derived(computeBatchProgressPercent(batch));
  const active = $derived(isActiveImportStatus(batch?.status));
  const terminal = $derived(isTerminalImportStatus(batch?.status));
  const rateLimitUntil = $derived(batch?.rate_limit_until ?? stats?.rate_limit_until ?? null);

  $effect(() => {
    if (!rateLimitUntil) {
      if (tickTimer) {
        clearInterval(tickTimer);
        tickTimer = null;
      }
      return;
    }
    nowMs = Date.now();
    tickTimer = setInterval(() => {
      nowMs = Date.now();
    }, 500);
    return () => {
      if (tickTimer) {
        clearInterval(tickTimer);
        tickTimer = null;
      }
    };
  });

  onDestroy(() => {
    if (tickTimer) {
      clearInterval(tickTimer);
      tickTimer = null;
    }
  });

  const rateCountdown = $derived(formatCountdownSeconds(rateLimitUntil, nowMs));
  const needsReauth = $derived(
    Boolean(
      batch &&
        batch.mode !== 'archive_json' &&
        (batch.needs_reauth || (!imp.session && (batch.status === 'paused' || batch.status === 'failed')))
    )
  );
  const targetSlug = $derived(
    stats?.target_channel_slug || batch?.mapping?.target_channel_slug || ''
  );
  const preservedChannelsNote = $derived(formatPreservedChannelsNote(batch?.rollback));
  const canUndo = $derived(
    Boolean(
      batch &&
        batch.can_rollback !== false &&
        (batch.status === 'paused' ||
          batch.status === 'completed' ||
          batch.status === 'partial' ||
          batch.status === 'cancelled' ||
          batch.status === 'failed') &&
        (stats?.imported_items ?? 0) > 0
    )
  );

  const heading = $derived.by(() => {
    switch (batch?.status) {
      case 'running':
        return 'Importing from Discord…';
      case 'rate_limited':
        return 'Paused for Discord rate limit';
      case 'paused':
        return 'Import paused';
      case 'completed':
        return 'Import complete';
      case 'partial':
        return 'Import finished with skipped items';
      case 'failed':
        return 'Import stopped on an error';
      case 'cancelled':
        return 'Import cancelled';
      case 'rolling_back':
        return 'Undoing import…';
      case 'rolled_back':
        return 'Import undone';
      default:
        return 'Preparing import…';
    }
  });

  async function handleReauthSubmit(e: SubmitEvent) {
    e.preventDefault();
    const ok = await imp.reauthAndResume(reauthToken);
    if (ok) reauthToken = '';
  }

  async function handleConfirmUndo() {
    confirmUndo = false;
    await imp.rollback();
  }
</script>

<div class="flex flex-col h-full min-h-0">
  <div class="flex-1 overflow-y-auto px-6 py-6 space-y-5">
    <!-- Status header & progress bar -->
    <div class="space-y-3">
      <div class="flex items-start justify-between gap-3">
        <div class="min-w-0 space-y-0.5">
          <div class="flex items-center gap-2">
            {#if batch?.status === 'running' || batch?.status === 'rolling_back'}
              <svg class="w-4 h-4 wzyrm-spin text-[var(--accent)] shrink-0" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                <circle cx="8" cy="8" r="6" stroke="currentColor" stroke-opacity="0.25" stroke-width="1.6" />
                <path d="M14 8a6 6 0 0 0-6-6" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
              </svg>
            {:else if batch?.status === 'completed'}
              <Icon name="check-circle" size={16} class="text-[var(--status-ok)] shrink-0" />
            {:else if batch?.status === 'failed'}
              <Icon name="alert-circle" size={16} class="text-[var(--status-danger)] shrink-0" />
            {:else if batch?.status === 'paused' || batch?.status === 'rate_limited' || batch?.status === 'partial'}
              <Icon name="clock" size={16} class="text-[var(--status-warn)] shrink-0" />
            {/if}
            <h3 class="text-[14.5px] font-semibold tracking-[-0.015em] text-[var(--ink-primary)] truncate">
              {heading}
            </h3>
          </div>
          <div class="text-[11.5px] text-[var(--ink-muted)] truncate">
            {batch?.label || 'Discord import'}{stats?.current_channel_name ? ` · #${stats.current_channel_name}` : ''}
          </div>
        </div>
        <span class="font-mono-meta text-[13px] font-medium text-[var(--ink-primary)] tabular-nums shrink-0">
          {pct}%
        </span>
      </div>

      <div class="h-2 rounded-full bg-[var(--bg-selected)] overflow-hidden">
        <ProgressFill percent={pct} minimum={batch?.status === 'running' ? 3 : 0} />
      </div>
    </div>

    <!-- Live Rate-Limit Countdown / Offline Reconnecting Banner -->
    {#if imp.pollOffline && active}
      <div role="status" class="rounded-lg bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/30 p-3 flex items-center gap-2.5 text-[12px] text-[var(--status-warn-ink)]">
        <Icon name="alert-circle" size={15} class="shrink-0" />
        <span>
          Unable to reach the wzyrm hub — retrying automatically when your connection returns.
        </span>
      </div>
    {/if}

    {#if (batch?.status === 'rate_limited' || rateCountdown) && rateCountdown && rateCountdown !== '0s'}
      <div class="rounded-lg bg-[var(--status-warn-soft)] border border-[var(--status-warn)]/30 p-3 flex items-center gap-2.5 text-[12px] text-[var(--status-warn-ink)]">
        <Icon name="clock" size={15} class="shrink-0" />
        <span>
          {stats?.rate_limit_reason || 'Discord requested a brief cooldown.'} Resuming automatically in <strong class="font-mono-meta tabular-nums">{rateCountdown}</strong>.
        </span>
      </div>
    {/if}

    <!-- Live Tabular Metrics Grid -->
    <div class="grid grid-cols-2 sm:grid-cols-4 gap-2.5">
      <div class="px-3 py-2.5 rounded-lg bg-[var(--bg-subtle)]/65 border border-[var(--border-hairline)]">
        <div class="text-[11px] text-[var(--ink-muted)]">Items imported</div>
        <div class="font-mono-meta text-[16px] font-semibold text-[var(--ink-primary)] tabular-nums mt-0.5">
          {(stats?.imported_items ?? 0).toLocaleString()}
          {#if stats?.total_estimated}
            <span class="text-[11px] font-normal text-[var(--ink-muted)]">
              / {stats.total_is_approximate ? '~' : ''}{stats.total_estimated.toLocaleString()}
            </span>
          {/if}
        </div>
      </div>

      <div class="px-3 py-2.5 rounded-lg bg-[var(--bg-subtle)]/65 border border-[var(--border-hairline)]">
        <div class="text-[11px] text-[var(--ink-muted)]">Attachments</div>
        <div class="font-mono-meta text-[16px] font-semibold text-[var(--ink-primary)] tabular-nums mt-0.5">
          {(stats?.imported_attachments ?? 0).toLocaleString()}
        </div>
      </div>

      <div class="px-3 py-2.5 rounded-lg bg-[var(--bg-subtle)]/65 border border-[var(--border-hairline)]">
        <div class="text-[11px] text-[var(--ink-muted)]">Data saved</div>
        <div class="font-mono-meta text-[16px] font-semibold text-[var(--ink-primary)] tabular-nums mt-0.5">
          {formatBytes(stats?.imported_bytes ?? 0)}
        </div>
      </div>

      <div class="px-3 py-2.5 rounded-lg bg-[var(--bg-subtle)]/65 border border-[var(--border-hairline)]">
        <div class="text-[11px] text-[var(--ink-muted)]">Skipped</div>
        <div class="font-mono-meta text-[16px] font-semibold text-[var(--ink-primary)] tabular-nums mt-0.5">
          {((stats?.skipped_duplicates ?? 0) + (stats?.skipped_excluded ?? 0)).toLocaleString()}
        </div>
      </div>
    </div>

    {#if (stats?.created_channels ?? 0) > 0 || (stats?.created_threads ?? 0) > 0 || (stats?.skipped_attachments ?? 0) > 0 || (stats?.failed_attachments ?? 0) > 0}
      <div class="flex flex-wrap items-center gap-x-4 gap-y-1 font-mono-meta text-[11px] text-[var(--ink-muted)] tabular-nums">
        {#if (stats?.created_channels ?? 0) > 0}
          <span>{stats?.created_channels} {stats?.created_channels === 1 ? 'channel' : 'channels'} created</span>
        {/if}
        {#if (stats?.created_threads ?? 0) > 0}
          <span>{stats?.created_threads} {stats?.created_threads === 1 ? 'thread' : 'threads'} created</span>
        {/if}
        {#if (stats?.skipped_attachments ?? 0) > 0}
          <span class="text-[var(--status-warn-ink)]">{stats?.skipped_attachments} expired {stats?.skipped_attachments === 1 ? 'attachment' : 'attachments'} skipped</span>
        {/if}
        {#if (stats?.failed_attachments ?? 0) > 0}
          <span class="text-[var(--status-warn-ink)]">{stats?.failed_attachments} attachment {stats?.failed_attachments === 1 ? 'download' : 'downloads'} failed</span>
        {/if}
      </div>
    {/if}

    {#if batch?.status === 'rolled_back' && preservedChannelsNote}
      <div class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/65 p-3 text-[12px] text-[var(--ink-secondary)] flex items-start gap-2">
        <Icon name="info" size={14} class="shrink-0 mt-0.5 text-[var(--ink-muted)]" />
        <span>{preservedChannelsNote}. Imported items from this batch were removed.</span>
      </div>
    {/if}

    <!-- 1-Field Inline Re-Auth Prompt when resuming a paused/restarted API batch -->
    {#if needsReauth && (batch?.status === 'paused' || batch?.status === 'failed')}
      <form
        onsubmit={handleReauthSubmit}
        class="rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-subtle)]/50 p-3.5 space-y-2.5"
      >
        <div class="space-y-0.5">
          <div class="text-[12.5px] font-medium text-[var(--ink-primary)]">
            Reconnect token to resume from checkpoint
          </div>
          <p class="text-[11.5px] text-[var(--ink-muted)]">
            Tokens are never written to disk. Paste your {batch.mode === 'api_user' ? 'temporary account token' : 'Discord bot token'} to continue right where this batch paused.
          </p>
        </div>
        <div class="flex items-center gap-2">
          <input
            type="password"
            autocomplete="off"
            spellcheck="false"
            bind:value={reauthToken}
            placeholder={batch.mode === 'api_user' ? 'Paste account token…' : 'Paste bot token…'}
            class="flex-1 h-8 px-2.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent)] font-mono-meta text-xs text-[var(--ink-primary)] outline-none"
          />
          <button
            type="submit"
            disabled={imp.reauthBusy || !reauthToken.trim()}
            class="h-8 px-3.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium transition-colors duration-100 cursor-pointer disabled:opacity-50 shrink-0"
          >
            {imp.reauthBusy ? 'Resuming…' : 'Reconnect & Resume'}
          </button>
        </div>
        {#if imp.reauthError}
          <div role="alert" class="text-[11.5px] text-[var(--status-danger-ink)]">{imp.reauthError}</div>
        {/if}
      </form>
    {/if}

    <!-- Errors / Warnings -->
    {#if batch?.error || batch?.error_message || imp.runError}
      <div role="alert" class="rounded-lg bg-[var(--status-danger-soft)] p-3 text-[11.5px] text-[var(--status-danger-ink)] flex items-start gap-2">
        <Icon name="alert-circle" size={14} class="shrink-0 mt-0.5" />
        <span>{imp.runError || batch?.error || batch?.error_message}</span>
      </div>
    {/if}

    {#if (stats?.warnings?.length ?? 0) > 0 || (batch?.warnings?.length ?? 0) > 0}
      {@const warningList = stats?.warnings?.length ? stats.warnings : (batch?.warnings ?? [])}
      <div class="rounded-lg bg-[var(--status-warn-soft)] p-3 space-y-1 text-[11.5px] text-[var(--status-warn-ink)]">
        {#each warningList.slice(0, 5) as warn}
          <div>{warn}</div>
        {/each}
      </div>
    {/if}

    <!-- Inline Undo Confirmation -->
    {#if confirmUndo}
      <div class="rounded-lg bg-[var(--status-danger-soft)] p-3.5 flex flex-wrap items-center justify-between gap-3">
        <div class="text-[12px] text-[var(--status-danger-ink)]">
          Undo removes all {(stats?.imported_items ?? 0).toLocaleString()} items and any empty channels created by this batch.
        </div>
        <div class="flex items-center gap-2 shrink-0">
          <button
            type="button"
            onclick={() => (confirmUndo = false)}
            class="h-7 px-2.5 rounded-md text-[11.5px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] cursor-pointer"
          >
            Cancel
          </button>
          <button
            type="button"
            disabled={imp.rollbackBusy}
            onclick={() => void handleConfirmUndo()}
            class="h-7 px-3 rounded-md danger-action text-[11.5px] font-medium cursor-pointer disabled:opacity-50"
          >
            {imp.rollbackBusy ? 'Undoing…' : 'Confirm undo'}
          </button>
        </div>
      </div>
    {/if}
  </div>

  <!-- Footer Controls -->
  <div class="px-6 py-3 border-t border-[var(--border-hairline)] flex flex-wrap items-center justify-between gap-2 shrink-0 bg-[var(--bg-elevated)]">
    <div class="flex flex-wrap items-center gap-2">
      {#if batch?.status === 'running' || batch?.status === 'rate_limited'}
        <button
          type="button"
          disabled={imp.runBusy}
          onclick={() => void imp.pause()}
          class="min-h-8 px-3 py-1.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium leading-tight text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer disabled:opacity-50"
        >
          <Icon name="pause" size={12} />
          <span>Pause</span>
        </button>
        <button
          type="button"
          disabled={imp.runBusy}
          onclick={() => void imp.cancel()}
          class="min-h-8 px-2.5 py-1.5 rounded-md text-xs leading-tight text-[var(--ink-muted)] hover:text-[var(--status-danger-ink)] hover:bg-[var(--status-danger-soft)] transition-colors duration-100 cursor-pointer disabled:opacity-50"
        >
          Cancel
        </button>
      {:else if batch?.status === 'paused' || batch?.status === 'failed'}
        {#if !needsReauth}
          <button
            type="button"
            disabled={imp.runBusy}
            onclick={() => void imp.resume()}
            class="min-h-8 px-3.5 py-1.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium leading-tight inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer disabled:opacity-50"
          >
            <Icon name="play" size={12} />
            <span>{batch.status === 'failed' ? 'Retry' : 'Resume'}</span>
          </button>
        {/if}
        {#if batch.status === 'paused'}
          <button
            type="button"
            disabled={imp.runBusy}
            onclick={() => void imp.cancel()}
            class="min-h-8 px-2.5 py-1.5 rounded-md text-xs leading-tight text-[var(--ink-muted)] hover:text-[var(--status-danger-ink)] hover:bg-[var(--status-danger-soft)] transition-colors duration-100 cursor-pointer disabled:opacity-50"
          >
            Cancel
          </button>
        {/if}
        {#if canUndo}
          <button
            type="button"
            disabled={imp.rollbackBusy}
            onclick={() => (confirmUndo = !confirmUndo)}
            class="min-h-8 px-3 py-1.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--status-danger)]/40 hover:bg-[var(--status-danger-soft)] text-xs font-medium leading-tight text-[var(--ink-secondary)] hover:text-[var(--status-danger-ink)] inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer disabled:opacity-50"
          >
            <Icon name="rotate-ccw" size={13} />
            <span>Undo this import</span>
          </button>
        {/if}
      {:else if canUndo}
        <button
          type="button"
          disabled={imp.rollbackBusy}
          onclick={() => (confirmUndo = !confirmUndo)}
          class="min-h-8 px-3 py-1.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--status-danger)]/40 hover:bg-[var(--status-danger-soft)] text-xs font-medium leading-tight text-[var(--ink-secondary)] hover:text-[var(--status-danger-ink)] inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer disabled:opacity-50"
        >
          <Icon name="rotate-ccw" size={13} />
          <span>Undo this import</span>
        </button>
      {/if}
    </div>

    <div class="flex flex-wrap items-center gap-2">
      {#if active}
        <button
          type="button"
          onclick={onRunInBackground}
          class="min-h-8 px-3.5 py-1.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium leading-tight transition-colors duration-100 cursor-pointer"
        >
          Run in background
        </button>
      {:else if terminal}
        {#if targetSlug && onJumpChannel && batch?.status !== 'rolled_back'}
          <button
            type="button"
            onclick={() => onJumpChannel(targetSlug)}
            class="min-h-8 px-3.5 py-1.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium leading-tight inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer"
          >
            <span>Jump to #{targetSlug}</span>
            <Icon name="arrow-right" size={13} />
          </button>
        {/if}
        <button
          type="button"
          onclick={onDone}
          class="min-h-8 px-3 py-1.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium leading-tight text-[var(--ink-primary)] transition-colors duration-100 cursor-pointer"
        >
          Done
        </button>
      {/if}
    </div>
  </div>
</div>
