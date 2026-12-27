<script lang="ts">
  import { onDestroy, tick } from 'svelte';
  import { copyTextWithFallback } from '../lib/assetActions';
  import { autofocus, escape } from '../lib/focus';
  import { formatBytes } from '../lib/format';
  import { isTauri, openExternalUrl } from '../lib/native';
  import { isSafeReleaseUrl } from '../lib/releaseNotes';
  import {
    compareVersions,
    composeUpdate,
    releasesUrl,
    resolveUpdateAction,
    type UpdateController
  } from '../lib/updates';
  import Icon from './Icon.svelte';
  import ProgressFill from './ProgressFill.svelte';
  import ReleaseNotes from './ReleaseNotes.svelte';

  let { updates, restartBlock, offlineCount, nas, revealRequested = false }: {
    updates: UpdateController;
    restartBlock: string;
    offlineCount: number;
    nas: boolean;
    revealRequested?: boolean;
  } = $props();

  const desktop = isTauri();
  const available = $derived($updates.result?.status === 'available' ? $updates.result : null);
  const progress = $derived($updates.progress);
  const action = $derived(available ? resolveUpdateAction(available, $updates, desktop) : null);
  const androidAppCurrent = $derived(
    Boolean(
      !desktop &&
      available &&
      $updates.isAndroidApp &&
      $updates.androidAppVersion &&
      compareVersions($updates.androidAppVersion, available.version) !== -1
    )
  );
  let confirming = $state<number>();
  let notesExpanded = $state(false);
  let panel = $state<HTMLDivElement>();
  let footerEl = $state<HTMLDivElement>();
  let copyLabel = $state('Copy');
  let timer: ReturnType<typeof setTimeout>;
  onDestroy(() => clearTimeout(timer));

  function handleExternalLink(event: MouseEvent, href: string) {
    if (!isSafeReleaseUrl(href)) {
      event.preventDefault();
      return;
    }
    if (desktop && event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
      event.preventDefault();
      openExternalUrl(href).catch(() => {});
    }
  }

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
    (footerEl ?? panel)?.scrollIntoView({ block: 'nearest' });
  }

  $effect(() => {
    if (!available && !$updates.error) return;
    const container = panel?.parentElement;
    if (!revealRequested && !container?.contains(document.activeElement)) return;
    let raf = 0;
    void tick().then(() => {
      const reveal = () => {
        container?.scrollIntoView({ block: 'nearest' });
        (footerEl ?? panel)?.scrollIntoView({ block: 'nearest' });
      };
      reveal();
      raf = requestAnimationFrame(reveal);
    });
    return () => cancelAnimationFrame(raf);
  });
</script>

{#snippet progressBlock()}
  {#if progress}
    <div class="space-y-2">
      <div role="status" class="row tabular-nums text-[12px]">
        {#if progress.stage === 'downloading'}
          <span class="font-medium text-[var(--ink-primary)]">Downloading…</span>
          <span class="font-mono-meta text-[11px] text-[var(--ink-secondary)]">
            {progress.percent === null ? formatBytes(progress.downloaded_bytes) : progress.percent + '%'}
          </span>
        {:else if progress.stage === 'verifying'}
          <span class="font-medium text-[var(--ink-primary)]">Verifying update…</span>
        {:else if progress.stage === 'permission_required'}
          <span class="font-medium text-[var(--ink-primary)]">
            {progress.message || 'Allow app installs from wzyrm in Android settings to continue.'}
          </span>
        {:else if progress.stage === 'installing'}
          <span class="font-medium text-[var(--ink-primary)]">
            {$updates.isAndroidApp ? 'Opening Android installer…' : 'Installing & restarting…'}
          </span>
        {:else}
          <span class="font-medium text-[var(--ink-primary)]">Restarting wzyrm…</span>
        {/if}
      </div>
      {#if progress.stage === 'downloading' && progress.percent !== null}
        <div role="progressbar" aria-label="Update download" aria-valuenow={progress.percent}
          class="h-1.5 overflow-hidden rounded-sm bg-[var(--bg-selected)]">
          <ProgressFill percent={progress.percent} />
        </div>
      {/if}
    </div>
  {/if}
{/snippet}

<div bind:this={panel} class="space-y-2.5 scroll-mb-4 text-[var(--ink-primary)]">
  {#if available && action}
    <div class="update-sheet">
      <ReleaseNotes
        notes={available.notes}
        version={available.version}
        pubDate={available.pub_date}
        releaseUrl={available.release_url}
        showReleaseLink={true}
        bind:expanded={notesExpanded}
      />

      <div bind:this={footerEl} data-update-footer class="sheet-footer scroll-mb-4" class:sticky-expanded={notesExpanded}>
        {#if progress}
          {@render progressBlock()}
        {:else if available.can_install && confirming === available.update_id}
          <div class="space-y-2.5" use:escape={() => confirming = undefined}>
            <p role="status" class="confirm-copy" class:blocked={!!restartBlock}>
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
          <div class="space-y-2.5">
            {#if $updates.error}
              <p role="status" class="error-banner">
                <Icon name="alert-circle" size={13} />
                <span>{$updates.error}</span>
              </p>
            {/if}
            {#if $updates.info?.reason}
              <p class="info-note">
                <Icon name="info" size={13} />
                <span>{$updates.info.reason}</span>
              </p>
            {:else if desktop && !available.can_install}
              <p class="info-note">
                <Icon name="info" size={13} />
                <span>In-app installation is unavailable for this release.</span>
              </p>
            {:else if androidAppCurrent}
              <p class="info-note">
                <Icon name="info" size={13} />
                <span>Android app is already on v{$updates.androidAppVersion}. Update your hub to v{available.version}.</span>
              </p>
            {/if}

            <div class="actions-row" class:has-primary={action.kind !== 'none'}>
              <div class="action-group primary-group">
                {#if action.kind === 'desktop-install'}
                  <button type="button" class="primary" onclick={() => confirming = available.update_id ?? undefined}>
                    <Icon name="download" size={14} /> Download &amp; Install
                  </button>
                {:else if action.kind === 'android-native-install'}
                  <button type="button" class="primary" disabled={$updates.checking} onclick={() => void updates.install()}>
                    <Icon name="download" size={14} /> {action.label}
                  </button>
                {:else if action.kind === 'link'}
                  <a class="primary" href={action.href} target="_blank" rel="noopener noreferrer"
                    onclick={(e) => handleExternalLink(e, action.href)}>
                    <Icon name="download" size={14} /> {action.label}
                  </a>
                {:else}
                  <button type="button" class="outline-button" disabled={$updates.checking} onclick={check}>
                    Check for updates
                  </button>
                {/if}
              </div>

              {#if action.kind !== 'none' || $updates.reminder}
                <div class="action-group secondary-group">
                  {#if $updates.reminder}
                    <button type="button" class="quiet" onclick={updates.dismiss}>Hide reminder</button>
                  {/if}
                  {#if action.kind !== 'none'}
                    <button type="button" class="outline-button" disabled={$updates.checking} onclick={check}>
                      Check for updates
                    </button>
                  {/if}
                </div>
              {/if}
            </div>

            {#if nas}
              <div class="nas-block">
                <p class="hint">If you use Docker Compose, run this in the project folder on your NAS.</p>
                <div class="row mt-1.5">
                  <code class="nas-code font-mono-meta text-[11px] select-all">{composeUpdate}</code>
                  <button type="button" class="outline-button" onclick={copyCommand} aria-live="polite">
                    <Icon name={copyLabel === 'Copied' ? 'check' : 'copy'} size={13} />{copyLabel}
                  </button>
                </div>
              </div>
            {/if}
          </div>
        {/if}
      </div>
    </div>
  {:else if progress}
    <div class="status-panel">
      {@render progressBlock()}
    </div>
  {:else}
    <div class="row">
      <div role="status" class="min-w-0 text-[var(--ink-secondary)]">
        {#if $updates.checking}
          Checking for updates…
        {:else if $updates.error}
          <span class="error-text">{$updates.error}</span>
        {:else if $updates.reminder}
          Update available · <span class="version font-mono-meta">v{$updates.reminder}</span>
        {:else if $updates.result?.status === 'up_to_date'}
          <span class="status-ok">
            <Icon name="check-circle" size={13} />
            <span>Up to date · <span class="font-mono-meta">v{$updates.current}</span></span>
          </span>
        {:else}
          <a class="inline-link" href={releasesUrl + '/latest'} target="_blank" rel="noopener noreferrer"
            onclick={(e) => handleExternalLink(e, releasesUrl + '/latest')}>
            Open Release Page <Icon name="external-link" size={12} />
          </a>
        {/if}
      </div>
      <button type="button" class="outline-button" disabled={$updates.checking} onclick={check}>
        {$updates.error ? 'Retry' : 'Check for updates'}
      </button>
    </div>
    {#if $updates.info?.reason}
      <p class="hint">{$updates.info.reason}</p>
    {/if}
    {#if $updates.error}
      <a class="inline-link" href={releasesUrl + '/latest'} target="_blank" rel="noopener noreferrer"
        onclick={(e) => handleExternalLink(e, releasesUrl + '/latest')}>
        Open Release Page <Icon name="external-link" size={12} />
      </a>
    {/if}
  {/if}
</div>

<style>
  .update-sheet {
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-card);
    background: var(--bg-canvas);
    overflow: clip;
  }

  .sheet-footer {
    padding: 10px 14px;
    background: var(--bg-subtle);
    border-top: 1px solid var(--border-hairline);
  }

  .sheet-footer.sticky-expanded {
    position: sticky;
    bottom: -16px;
    z-index: 2;
  }

  .status-panel {
    padding: 12px 14px;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-card);
    background: var(--bg-subtle);
  }

  .row,
  .actions-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
  }

  .action-group {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
  }

  .version {
    color: var(--ink-primary);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    padding: 1px 6px;
    border-radius: 4px;
  }

  .status-ok {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    color: var(--ink-secondary);
  }

  .status-ok :global(svg) {
    color: var(--status-ok);
  }

  .hint {
    margin: 0;
    color: var(--ink-secondary);
    font-size: 11.5px;
    line-height: 1.5;
  }

  .info-note {
    margin: 0;
    display: flex;
    align-items: flex-start;
    gap: 6px;
    font-size: 11.5px;
    line-height: 1.45;
    color: var(--ink-secondary);
  }

  .info-note :global(svg) {
    margin-top: 2px;
    color: var(--ink-muted);
  }

  .error-banner {
    margin: 0;
    display: flex;
    align-items: flex-start;
    gap: 6px;
    padding: 7px 9px;
    border-radius: var(--radius-control);
    background: var(--status-danger-soft);
    color: var(--status-danger-ink);
    font-size: 11.5px;
    line-height: 1.45;
  }

  .error-banner :global(svg) {
    margin-top: 1px;
  }

  .error-text {
    color: var(--status-danger-ink);
  }

  .confirm-copy {
    margin: 0;
    font-size: 12px;
    line-height: 1.5;
    color: var(--ink-primary);
  }

  .confirm-copy.blocked {
    color: var(--status-warn-ink);
  }

  .nas-block {
    border-top: 1px solid var(--border-hairline);
    padding-top: 10px;
  }

  .nas-code {
    padding: 4px 8px;
    border-radius: var(--radius-control);
    background: var(--bg-canvas);
    border: 1px solid var(--border-subtle);
    color: var(--ink-primary);
    overflow-wrap: anywhere;
  }

  button,
  a {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    cursor: pointer;
    font-size: 11.5px;
    text-decoration: none;
  }

  button,
  a.primary {
    padding: 5px 10px;
    min-height: 28px;
    border-radius: var(--radius-control);
    font-weight: 500;
    transition: background-color 110ms ease, border-color 110ms ease, color 110ms ease;
  }

  button:disabled {
    cursor: default;
    color: var(--ink-secondary);
    background: var(--bg-subtle);
    opacity: 0.7;
  }

  .outline-button {
    background: var(--bg-canvas);
    border: 1px solid var(--border-subtle);
    color: var(--ink-primary);
  }

  .outline-button:hover:enabled {
    border-color: var(--border-strong);
    background: var(--bg-hover);
  }

  .primary {
    background: var(--action-primary-bg);
    color: var(--action-primary-ink);
  }

  .primary:hover:not(:disabled) {
    background: var(--action-primary-hover);
  }

  .inline-link {
    color: var(--accent);
  }

  .inline-link:hover {
    text-decoration: underline;
    text-underline-offset: 2px;
  }

  .quiet {
    color: var(--ink-secondary);
    font-weight: 400;
    padding-inline: 4px;
    background: transparent;
  }

  .quiet:hover {
    color: var(--ink-primary);
    text-decoration: underline;
    text-underline-offset: 2px;
  }

  @media (max-width: 480px) {
    .actions-row.has-primary {
      flex-direction: column;
      align-items: stretch;
    }

    .actions-row.has-primary .primary-group,
    .actions-row.has-primary .secondary-group {
      width: 100%;
    }

    .actions-row.has-primary .primary-group :is(button, a.primary) {
      width: 100%;
      justify-content: center;
    }

    .actions-row.has-primary .secondary-group {
      justify-content: space-between;
    }
  }

  @media (pointer: coarse) {
    .sheet-footer {
      padding: 12px;
    }

    button,
    a.primary {
      min-height: 44px;
      padding: 10px 14px;
      font-size: 13px;
      gap: 6px;
    }

    .quiet {
      min-height: 44px;
      padding-inline: 8px;
      font-size: 12.5px;
    }

    .inline-link {
      min-height: 44px;
    }
  }
</style>
