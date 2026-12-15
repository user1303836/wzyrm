<script lang="ts">
  import { onDestroy, tick } from 'svelte';
  import { copyTextWithFallback } from '../lib/assetActions';
  import { autofocus, escape } from '../lib/focus';
  import { formatBytes } from '../lib/format';
  import { isTauri } from '../lib/native';
  import { composeUpdate, releaseNotes, releasesUrl, type UpdateController } from '../lib/updates';
  import Icon from './Icon.svelte';
  import ProgressFill from './ProgressFill.svelte';

  let { updates, restartBlock, offlineCount, nas }: {
    updates: UpdateController;
    restartBlock: string;
    offlineCount: number;
    nas: boolean;
  } = $props();

  const desktop = isTauri();
  const available = $derived($updates.result?.status === 'available' ? $updates.result : null);
  const progress = $derived($updates.progress);
  const notes = $derived(releaseNotes(available?.notes ?? null));
  let confirming = $state<number>();
  let panel = $state<HTMLDivElement>();
  let copyLabel = $state('Copy');
  let timer: ReturnType<typeof setTimeout>;
  onDestroy(() => clearTimeout(timer));

  async function copyCommand() {
    const ok = await copyTextWithFallback(composeUpdate);
    if (!panel) return;
    copyLabel = ok ? 'Copied' : 'Select to copy';
    clearTimeout(timer);
    timer = setTimeout(() => copyLabel = 'Copy', 1500);
  }

  async function check() {
    await updates.check();
    await tick();
    panel?.scrollIntoView({ block: 'nearest' });
  }

  $effect(() => {
    if (!available && !$updates.error) return;
    const container = panel?.parentElement;
    if (container?.contains(document.activeElement)) {
      void tick().then(() => container.scrollIntoView({ block: 'nearest' }));
    }
  });
</script>

<div bind:this={panel} class="space-y-2.5 scroll-mb-4 text-[var(--ink-primary)]">
  {#if progress}
    <div role="status" class="row tabular-nums">
      {#if progress.stage === 'downloading'}
        <span>Downloading…</span>
        <span class="font-mono-meta text-[11px]">
          {progress.percent === null ? formatBytes(progress.downloaded_bytes) : progress.percent + '%'}
        </span>
      {:else if progress.stage === 'verifying'}
        <span>Verifying update…</span>
      {:else if progress.stage === 'installing'}
        <span>Installing &amp; restarting…</span>
      {:else}
        <span>Restarting wzyrm…</span>
      {/if}
    </div>
    {#if progress.stage === 'downloading' && progress.percent !== null}
      <div role="progressbar" aria-label="Update download" aria-valuenow={progress.percent}
        class="h-1 overflow-hidden rounded-sm bg-[var(--bg-selected)]">
        <ProgressFill percent={progress.percent} />
      </div>
    {/if}
  {:else}
    <div class="row">
      <div role="status" class="min-w-0 text-[var(--ink-secondary)]">
        {#if $updates.checking}
          Checking…
        {:else if $updates.error && !available}
          {$updates.error}
        {:else if available || $updates.reminder}
          Update available · <span class="version font-mono-meta">v{available?.version ?? $updates.reminder}</span>
        {:else if $updates.result?.status === 'up_to_date'}
          Up to date · <span class="font-mono-meta">v{$updates.current}</span>
        {:else}
          <a href={releasesUrl + '/latest'} target="_blank" rel="noopener noreferrer">Open Release Page <Icon name="external-link" size={12} /></a>
        {/if}
      </div>
      <button type="button" class="outline-button" disabled={$updates.checking} onclick={check}>
        {$updates.error && !available ? 'Retry' : 'Check for updates'}
      </button>
    </div>
    {#if $updates.info?.reason}
      <p class="hint">{$updates.info.reason}</p>
    {:else if desktop && available && !available.can_install}
      <p class="hint">In-app installation is unavailable for this release.</p>
    {/if}

    {#if available}
      {#if notes}
        <p class="notes" aria-label="Release notes">{notes}</p>
      {/if}
      {#if $updates.error}<p role="status" class="hint">{$updates.error}</p>{/if}
      {#if available.can_install && confirming === available.update_id}
        <div class="space-y-2" use:escape={() => confirming = undefined}>
          <p role="status" class="leading-relaxed">
            {#if restartBlock}
              {restartBlock}
            {:else}
              wzyrm will restart after downloading. Save staged files and finish recordings in all windows first.
              {#if offlineCount}
                You have {offlineCount} pending {offlineCount === 1 ? 'transfer' : 'transfers'}.
              {/if}
            {/if}
          </p>
          <div class="row">
            <button type="button" class="outline-button scroll-mb-4" use:autofocus onclick={() => confirming = undefined}>Cancel</button>
            <button type="button" class="primary" disabled={!!restartBlock}
              onclick={() => {
                if (restartBlock) return;
                confirming = undefined;
                void updates.install();
              }}>Install &amp; Restart</button>
          </div>
        </div>
      {:else}
        <div class="row">
          <div class="flex items-center gap-3 flex-wrap">
            {#if available.can_install}
              <button type="button" class="primary" onclick={() => confirming = available.update_id ?? undefined}>
                <Icon name="download" size={14} /> Download &amp; Install
              </button>
            {/if}
            <a href={available.release_url} target="_blank" rel="noopener noreferrer">
              {desktop && !available.can_install ? 'Download Release' : 'Open Release Page'} <Icon name="external-link" size={12} />
            </a>
          </div>
          {#if $updates.reminder}
            <button type="button" class="quiet" onclick={updates.dismiss}>Hide reminder</button>
          {/if}
        </div>
      {/if}
      {#if nas}
        <div>
          <p class="hint">If you use Docker Compose, run this in the project folder on your NAS.</p>
          <div class="row mt-1.5">
            <code class="font-mono-meta text-[11px] select-all">{composeUpdate}</code>
            <button type="button" class="outline-button" onclick={copyCommand} aria-live="polite">
              <Icon name={copyLabel === 'Copied' ? 'check' : 'copy'} size={13} />{copyLabel}
            </button>
          </div>
        </div>
      {/if}
    {:else if $updates.error}
      <a href={releasesUrl + '/latest'} target="_blank" rel="noopener noreferrer">Open Release Page <Icon name="external-link" size={12} /></a>
    {/if}
  {/if}
</div>

<style>
  .row { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px; }
  .version { color: var(--ink-primary); background: var(--bg-subtle); padding: 2px 5px; border-radius: 4px; }
  .hint, .notes { color: var(--ink-secondary); font-size: 11.5px; line-height: 1.5; }
  .notes {
    max-height: clamp(64px, 40vh - 160px, 112px);
    overflow-y: auto;
    white-space: pre-line;
    overflow-wrap: anywhere;
    background: var(--bg-subtle);
    border-radius: var(--radius-control);
    padding: 8px 10px;
    user-select: text;
  }
  button, a { display: inline-flex; align-items: center; gap: 5px; cursor: pointer; font-size: 11.5px; }
  button { padding: 5px 10px; min-height: 28px; border-radius: var(--radius-control); font-weight: 500; }
  button:disabled { cursor: default; color: var(--ink-secondary); background: var(--bg-subtle); }
  .outline-button { background: var(--bg-canvas); border: 1px solid var(--border-subtle); }
  .outline-button:hover:enabled { border-color: var(--border-strong); }
  .primary { background: var(--action-primary-bg); color: var(--action-primary-ink); }
  .primary:hover:enabled { background: var(--action-primary-hover); }
  a { color: var(--accent); }
  .quiet { color: var(--ink-secondary); font-weight: 400; padding-inline: 0; }
  a:hover, .quiet:hover { text-decoration: underline; }
</style>
