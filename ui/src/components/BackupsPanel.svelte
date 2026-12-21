<script lang="ts">
  import { onMount, tick } from 'svelte';
  import {
    cancelBackup, disconnectBackup, forgetBackupSignIn, getBackupProviders, getBackupSignIn,
    getBackupStatus, getEffectiveHubUrl, inspectBackup, issueBackupKey, restoreBackup, reviewBackup,
    runBackupNow, startBackupSignIn, updateBackupConfig
  } from '../lib/api';
  import {
    backupDate, backupError, backupProgress, backupTitle, count, destinationName, linkedCount, unavailableReason
  } from '../lib/backups';
  import { autofocus } from '../lib/focus';
  import { formatBytes, formatTimeExact } from '../lib/format';
  import { isTauri, openExternalUrl, pickFolder } from '../lib/native';
  import type {
    BackupConnection, BackupDestination, BackupInspectResponse, BackupProvider, BackupReview,
    BackupSettings, BackupSource, BackupStatus
  } from '../lib/types';
  import BackupKey from './BackupKey.svelte';
  import BackupPoints from './BackupPoints.svelte';
  import Icon from './Icon.svelte';
  import ProgressFill from './ProgressFill.svelte';
  import './backups.css';

  let { liveBackupStatus, initialAction, wsConnected, onLibraryRestored, onClose, onToast }: {
    liveBackupStatus: BackupStatus | null;
    initialAction: 'none' | 'restore';
    wsConnected: boolean;
    onLibraryRestored?: () => Promise<void> | void;
    onClose: () => void;
    onToast?: (message: string) => void;
  } = $props();

  type Step = 'home' | 'choose' | 'folder' | 'connecting' | 'review' | 'save' | 'unlock' | 'points' | 'disconnect';
  type Mode = 'setup' | 'restore' | 'edit' | 'reconnect';
  const localHub = ['127.0.0.1', 'localhost', '[::1]'].includes(new URL(getEffectiveHubUrl()).hostname);
  const browse = localHub && isTauri();
  const schedules = new Map([[6, 'Every 6 hours'], [12, 'Every 12 hours'], [24, 'Daily'], [168, 'Weekly']]);

  let st = $state<BackupStatus>();
  let providers = $state<BackupProvider[]>([]);
  let step = $state<Step>('home');
  let mode = $state<Mode>('setup');
  let provider = $state<BackupDestination>('folder');
  let folder = $state('');
  let synced = $state(false);
  let include = $state(false);
  let review = $state<BackupReview>();
  let issued = $state('');
  let connection = $state<BackupConnection>();
  let source = $state<BackupSource>({});
  let info = $state<BackupInspectResponse>();
  let selected = $state('');
  let error = $state('');
  let busy = $state(false);
  let stopping = $state(false);
  let disposed = false;
  let signInTimer: ReturnType<typeof setTimeout>;
  const cloud = $derived(providers.find(p => p.id === st?.provider));
  const running = $derived(st?.running || busy);
  const restore = $derived(mode === 'restore');

  function message(err: unknown) {
    return err instanceof Error ? err.message : 'Couldn’t reach the hub. Try again.';
  }

  let controls = $state<HTMLFieldSetElement>();
  let reviewTitle = $state<HTMLElement>();
  async function perform(task: () => Promise<void>) {
    if (busy) return;
    const previous = document.activeElement;
    const restoreControl = previous instanceof HTMLElement && controls?.contains(previous);
    const previousStep = step;
    busy = true;
    error = '';
    try {
      await task();
    } catch (err) {
      error = message(err);
    } finally {
      busy = false;
      stopping = false;
      if (restoreControl) void tick().then(() => {
        if (disposed || running || !controls?.isConnected) return;
        const active = document.activeElement;
        if (active !== document.body && active !== controls.closest('[data-wzyrm-part="modal"]')) return;
        if (step === 'folder' && error) controls.querySelector<HTMLInputElement>('[data-backup-dest-input]')?.focus();
        else if (step === 'review' && previousStep !== step) reviewTitle?.focus();
        else if (previous.isConnected) previous.focus({ preventScroll: true });
      });
      if (disposed) endSignIn();
      else if (st?.running) void getBackupStatus().then(s => st = s).catch(() => {});
    }
  }

  function refresh() {
    void perform(async () => {
      [st, providers] = await Promise.all([getBackupStatus(), getBackupProviders()]);
    });
  }

  onMount(() => {
    if (initialAction === 'restore') choose('restore');
    refresh();
    return () => {
      disposed = true;
      clearTimeout(signInTimer);
      if (!busy) endSignIn();
    };
  });

  $effect(() => {
    if (liveBackupStatus) st = liveBackupStatus;
  });

  $effect(() => {
    if (!running) return;
    let active = true;
    let timer = setTimeout(poll, 800);
    async function poll() {
      try {
        const status = await getBackupStatus();
        if (active) st = status;
      } catch {}
      if (active) timer = setTimeout(poll, 1200);
    }
    return () => { active = false; clearTimeout(timer); };
  });

  function endSignIn() {
    clearTimeout(signInTimer);
    if (connection) void forgetBackupSignIn(connection.connection_id).catch(() => {});
    connection = undefined;
  }

  function reset() {
    endSignIn();
    step = 'home';
    mode = 'setup';
    provider = 'folder';
    folder = issued = selected = error = '';
    synced = include = false;
    source = {};
    review = info = undefined;
  }

  function choose(next: 'restore' | 'setup') {
    reset();
    mode = next;
    step = 'choose';
  }

  function back() {
    if (step === 'save') {
      issued = error = '';
      step = 'review';
    } else if (step === 'unlock' && info?.found) {
      error = '';
      step = 'points';
    } else if (!['choose', 'disconnect'].includes(step) && (mode === 'setup' || mode === 'restore')) {
      choose(mode);
    } else {
      reset();
    }
  }

  function settings(): BackupSettings {
    return {
      provider, destination: provider === 'folder' ? folder.trim() : undefined,
      connection_id: connection?.connection_id, synced_folder: synced,
      include_linked_originals: include, enabled: st?.encrypted ? st.enabled : true,
      interval_hours: st?.interval_hours || 24
    };
  }

  async function reviewSettings(linked = include) {
    review = await reviewBackup({ ...settings(), include_linked_originals: linked });
    include = linked;
    if (review.destination) folder = review.destination;
    synced = review.synced_folder;
    step = 'review';
  }

  function edit() {
    if (!st?.provider) return;
    mode = st.encrypted ? 'edit' : 'setup';
    provider = st.provider;
    folder = st.destination;
    synced = st.synced_folder;
    include = st.include_linked_originals;
    void perform(() => reviewSettings());
  }

  function startSignIn(p: BackupProvider, reconnect = false) {
    if (reconnect) {
      mode = 'reconnect';
      include = !!st?.include_linked_originals;
    }
    provider = p.id;
    void perform(async () => {
      endSignIn();
      connection = await startBackupSignIn(p.id);
      if (disposed) return endSignIn();
      step = 'connecting';
      if (connection.url) void openExternalUrl(connection.url).catch(() => {});
      signInTimer = setTimeout(() => void pollSignIn(connection!.connection_id), 1200);
    });
  }

  async function pollSignIn(id: string) {
    try {
      const result = await getBackupSignIn(id);
      if (disposed || id !== connection?.connection_id) return;
      if (!result.connected) {
        signInTimer = setTimeout(() => void pollSignIn(id), 1500);
        return;
      }
      connection = result;
      void perform(async () => {
        if (mode === 'reconnect') await save();
        else if (restore) {
          source = { provider, connection_id: id };
          step = 'unlock';
        } else await reviewSettings();
      });
    } catch (err) {
      if (id === connection?.connection_id) {
        endSignIn();
        back();
        error = message(err);
      }
    }
  }

  async function useFolder() {
    if (restore) await inspect({ provider: 'folder', path: folder.trim() });
    else await reviewSettings();
  }

  function openFolder() {
    provider = 'folder';
    step = 'folder';
    if (browse) void perform(async () => {
      const path = await pickFolder('Choose a backup folder');
      if (path) {
        folder = path;
        if (restore) await useFolder();
      }
    });
  }

  function schedule(update: Partial<BackupSettings>) {
    if (!st?.provider) return;
    const { provider, include_linked_originals, enabled, interval_hours } = st;
    void perform(async () => {
      st = await updateBackupConfig({ provider, include_linked_originals, enabled, interval_hours, ...update });
    });
  }

  async function save(key?: string) {
    const changes = settings();
    if (key) Object.assign(changes, {
      recovery_key: key, key_saved: true, enabled: true,
      review_id: review?.review_id, library_id: review?.library_id
    });
    st = await updateBackupConfig(changes);
    connection = undefined;
    reset();
    await run('run');
  }

  async function run(action: 'run' | 'verify') {
    const result = await runBackupNow(action);
    st = result.status;
    if (!result.ok && result.error !== st.last_error && result.error !== st.last_deep_verify_error) error = result.error || 'Backup failed';
    if (result.ok) onToast?.(action === 'verify' ? 'All recovery points verified' :
      st.verification_level === 'cloud_verified' ? 'Cloud backup verified' : backupTitle(st));
  }

  async function cancel() {
    stopping = true;
    try { st = await cancelBackup(); }
    catch (err) { error = message(err); }
    finally { stopping = false; }
  }

  async function inspect(input: BackupSource) {
    const result = await inspectBackup(input);
    if (result.error) throw new Error(result.error);
    if (!result.locked && !result.found) throw new Error('No wzyrm backups found. Check the folder and try again.');
    info = result;
    source = input;
    if (result.locked) {
      step = 'unlock';
      return;
    }
    if (!result.snapshots.some(p => p.filename === selected)) selected = result.snapshots[0].filename;
    step = 'points';
  }

  function viewBackups(legacy = false) {
    reset();
    mode = 'restore';
    void perform(() => inspect({ active: true, legacy }));
  }

  function restorePoint(confirmed: boolean) {
    if (!info?.library_id) return;
    const request = { ...source, snapshot: selected, library_id: info.library_id, target: info.target, confirm_replace: confirmed };
    void perform(async () => {
      const result = await restoreBackup(request);
      connection = undefined;
      reset();
      onClose();
      if (!wsConnected) await onLibraryRestored?.();
      onToast?.('Library restored · ' + count(result.restored_blobs, 'file') + ' verified');
    });
  }
</script>

<div class="backups" data-backups-section="true">
  {#if !st}
    {#if error}
      <p role="alert">{backupError(error)}</p>
      <button type="button" onclick={refresh}>Retry</button>
    {:else}
      <p role="status">Checking backup settings…</p>
    {/if}
  {:else}
    {#if st.running}
      {@const progress = st.progress}
      <div role="status">
        <div class="line">
          <span>{backupProgress(progress)}</span>
          {#if !['reopening', 'disconnecting', 'configuring'].includes(progress.phase || '')}
            <button type="button" onclick={cancel} disabled={stopping}>{stopping ? 'Stopping…' : 'Cancel'}</button>
          {/if}
        </div>
        {#if progress.total > 0}
          <div class="h-1 rounded-sm overflow-hidden bg-[var(--bg-subtle)] mt-2">
            <ProgressFill percent={progress.completed / progress.total * 100} />
          </div>
        {/if}
      </div>
    {/if}
    {#if error}<p role="alert">{backupError(error)}</p>{/if}

    <fieldset bind:this={controls} disabled={running} aria-busy={running}>
      {#if step !== 'home'}
        <button type="button" class="plain" onclick={back}><Icon name="arrow-left" size={14} />Back</button>
      {/if}

      {#if step === 'home' && st.encrypted}
        <div class="line">
          <h3>{destinationName(st.provider)}</h3>
          <button type="button" class="plain" onclick={() => step = 'disconnect'}>Disconnect</button>
        </div>
        <p class="destination">{st.label || st.destination}</p>
        {#if st.last_error || st.warning || st.same_volume_as_storage}
          <div class="caution">
            {#if st.last_error}
              <div role="alert">
                <strong>Backup failed{st.last_attempt_at ? ' · ' + backupDate(st.last_attempt_at) : ''}</strong>
                <p>{backupError(st.last_error)}</p>
                {#if st.enabled && st.retry_at}<p>Next try · {backupDate(st.retry_at)}</p>{/if}
              </div>
              {#if cloud && !unavailableReason(cloud, localHub)}
                <button type="button" class="link" onclick={() => cloud && startSignIn(cloud, true)}>Reconnect {cloud.name}</button>
              {/if}
            {/if}
            {#if st.warning}<p>{st.warning}</p>{/if}
            {#if st.same_volume_as_storage}
              <p>This folder is on the same drive as your library. A separate drive protects against drive failure.</p>
            {/if}
          </div>
        {/if}

        <div class="summary">
          <div class="title">
            <Icon name={st.last_success_at ? 'check-circle' : 'clock'} size={16} />
            <span>{backupTitle(st)}{#if st.last_success_at}<time title={formatTimeExact(st.last_success_at)}>{' · ' + backupDate(st.last_success_at)}</time>{/if}</span>
          </div>
          {#if st.last_success_at}
            <p>{count(st.protected_items, 'item')} · {count(st.protected_blobs, 'file')} · {formatBytes(st.protected_bytes + st.database_bytes)} · {count(st.snapshots_count, 'recovery point')}</p>
          {/if}
          <div class="line">
            <span>
              {#if st.coverage.linked_unavailable}
                {count(st.coverage.linked_unavailable, 'linked file')} unavailable
              {:else if st.coverage.linked_excluded}
                {count(st.coverage.linked_excluded, 'linked file')} excluded
              {:else if st.coverage.linked_included}
                {count(st.coverage.linked_included, 'linked file')} included
              {:else}
                Notes, articles and managed files
              {/if}
            </span>
            <button type="button" class="link" onclick={edit}>Review</button>
          </div>
        </div>
        <div class="actions">
          <button type="button" class="primary" data-backup-run-btn="true" onclick={() => perform(() => run('run'))}>
            <Icon name="upload" size={14} />Back up now
          </button>
          <button type="button" onclick={() => viewBackups()}>View backups</button>
          <button type="button" onclick={() => choose('restore')}>Restore</button>
        </div>
        <div class="section">
          <div class="line">
            <div>
              <strong>Automatic backups{st.enabled ? '' : ' paused'}</strong>
              <p>Encrypted on {st.host} · Latest 7 recovery points</p>
            </div>
            <div class="actions">
              <select aria-label="Backup schedule" value={st.interval_hours}
                onchange={(e) => schedule({ interval_hours: Number(e.currentTarget.value) })}>
                {#if !schedules.has(st.interval_hours)}<option value={st.interval_hours}>Every {count(st.interval_hours, 'hour')}</option>{/if}
                {#each schedules as [hours, label]}<option value={hours}>{label}</option>{/each}
              </select>
              <button type="button" onclick={() => schedule({ enabled: !st?.enabled })}>
                <Icon name={st.enabled ? 'pause' : 'play'} size={14} />{st.enabled ? 'Pause' : 'Resume'}
              </button>
            </div>
          </div>
          <div class="line">
            <div>
              <strong>Full integrity check</strong>
              {#if st.last_deep_verify_error}
                <p role="alert">Integrity check failed · {backupError(st.last_deep_verify_error)}</p>
              {/if}
              {#if st.last_deep_verify_at}<p>Last checked · {backupDate(st.last_deep_verify_at)}</p>{/if}
              <p>Reads all backup files, including online-only files.</p>
              {#if st.enabled && st.next_deep_verify_at}<p>Next check · {backupDate(st.next_deep_verify_at)}</p>{/if}
            </div>
            <button type="button" disabled={!st.last_success_at} onclick={() => perform(() => run('verify'))}>Verify now</button>
          </div>
        </div>

        {#if st.legacy_available}
          <p class="caution">
            Older copies in this folder are still unencrypted. Keep them until you’ve restored an encrypted copy.
            <button type="button" class="link" onclick={() => viewBackups(true)}>View older backups</button>
          </p>
        {/if}

      {:else if step === 'disconnect'}
        <h3>Disconnect {destinationName(st.provider)}?</h3>
        <p>Automatic backups will stop. Your backups will stay where they are and this hub will forget its key and sign-in. You’ll need your saved recovery key to restore.</p>
        <div class="actions">
          <button type="button" class="primary" onclick={() => perform(async () => { st = await disconnectBackup(); reset(); })}>Disconnect</button>
          <button type="button" onclick={reset}>Cancel</button>
        </div>

      {:else if step === 'home' || step === 'choose'}
        {#if step === 'home' && st.legacy_available}
          <h3>Upgrade to encrypted backups</h3>
          <p>Automatic backups are paused. Older unencrypted copies in {st.destination} will stay in place. Keep them until you’ve restored an encrypted copy.</p>
          <div class="actions">
            <button type="button" class="primary" onclick={edit}>Upgrade to encrypted backups</button>
            <button type="button" onclick={() => viewBackups(true)}>View older backups</button>
          </div>
          <div class="section"></div>
        {/if}
        <h3>{restore ? 'Restore from backup' : 'Choose a backup destination'}</h3>
        {#if restore}
          <p>Sign in to the account you used for backups or choose the folder that holds them.</p>
          {#if st.encrypted}
            <button type="button" class="option" onclick={() => { source = { active: true }; step = 'unlock'; }}>
              <Icon name="shield" size={16} />
              <span>Use connected {destinationName(st.provider)}<small>{st.label || st.destination}</small></span>
              <Icon name="chevron-right" size={14} />
            </button>
          {/if}
        {:else}
          <p>{st.host} encrypts your library before saving a copy. You can keep using wzyrm while it backs up.</p>
        {/if}
        <div class="options">
          {#each providers as p (p.id)}
            {@const reason = unavailableReason(p, localHub)}
            {#if reason}
              <div class="option">
                <Icon name="globe" size={16} /><span>{p.name}</span><small>{reason}</small>
              </div>
            {:else}
              <button type="button" class="option" onclick={() => startSignIn(p)}>
                <Icon name="globe" size={16} /><span>{p.name}</span><small>Sign in</small><Icon name="external-link" size={14} />
              </button>
            {/if}
          {/each}
          <button type="button" class="option" onclick={openFolder}>
            <Icon name="folder-open" size={16} />
            <span>Choose a folder<small>iCloud Drive, Dropbox, OneDrive, external drive or network folder on {st.host}</small></span>
            <Icon name="chevron-right" size={14} />
          </button>
        </div>
        {#if !restore}
          <button type="button" class="link" data-backup-restore-toggle="true" onclick={() => choose('restore')}>Restore from backup</button>
        {/if}
      {:else if step === 'connecting'}
        <h3>Connect {destinationName(provider)}</h3>
        {#if connection?.url}
          <p role="status">Finish signing in through your browser, then return here.</p>
          <button type="button" class="link" onclick={() => connection?.url && openExternalUrl(connection.url)}>
            Open sign-in page <Icon name="external-link" size={14} />
          </button>
        {:else if connection?.connected}
          <p>Signed in as {connection.account}.</p>
          {#if error && mode === 'setup'}
            <button type="button" class="link" onclick={() => perform(() => reviewSettings())}>Retry review</button>
          {/if}
        {/if}
      {:else if step === 'folder'}
        <h3>{restore ? 'Find a backup folder' : 'Choose a folder'}</h3>
        <p>Use an existing folder that {st.host} can reach. {restore ? 'Choose wzyrm-backup or its parent folder.' : 'Choose a separate drive to protect against drive failure.'}</p>
        <form onsubmit={(e) => { e.preventDefault(); void perform(useFolder); }}>
          <label>
            Folder on {st.host}
            <input class="mt-1" data-backup-dest-input="true" type="text" bind:value={folder} spellcheck="false"
              autocomplete="off" use:autofocus={'select'} placeholder="Full folder path on the hub" />
          </label>
          {#if !restore}
            <label class="choice"><input type="checkbox" bind:checked={synced} />A cloud service syncs this folder</label>
          {/if}
          <div class="actions">
            <button type="submit" class="primary" disabled={!folder.trim()}>{restore ? 'Find backups' : 'Review backup'}</button>
            {#if browse}<button type="button" onclick={openFolder}>Browse</button>{/if}
          </div>
        </form>
      {:else if step === 'review' && review}
        <h3 bind:this={reviewTitle} tabindex="-1">Review your backup</h3>
        {#if review.legacy_available && mode === 'setup'}
          <p class="caution">There are unencrypted backups in this folder. They will stay in place. Keep them until you’ve restored an encrypted copy.</p>
        {/if}
        <dl>
          <dt>Library</dt><dd>{review.library_name} · {count(review.items, 'item')}</dd>
          <dt>{destinationName(provider)}</dt><dd>{review.account || folder}</dd>
          <dt>{mode === 'edit' ? 'Estimated size' : 'Estimated first backup'}</dt>
          <dd>{formatBytes(review.estimated_bytes)}{#if review.available_bytes !== undefined} · {formatBytes(review.available_bytes)} free{/if}</dd>
          <dt>Managed originals</dt><dd>{count(review.managed, 'file')} · {formatBytes(review.managed_bytes)}</dd>
        </dl>
        {#if mode === 'setup' && review.available_bytes !== undefined && review.estimated_bytes > review.available_bytes}
          <p class="caution">There may be too little space here for the first backup. Free up space or choose another destination.</p>
        {/if}
        {#if review.same_volume_as_storage}
          <p class="caution">This folder is on the same drive as your library. If the drive fails, you could lose both copies.</p>
        {/if}
        {#if review.synced_folder}
          <p>wzyrm checks the copy in this folder. Check the sync app to confirm it reached the cloud.</p>
        {/if}
        <div>
          <label class="choice">
            <input type="checkbox" checked={include} onchange={(e) => {
              const checked = e.currentTarget.checked;
              e.currentTarget.checked = include;
              void perform(() => reviewSettings(checked));
            }} />
            Include linked originals · {count(linkedCount(review), 'file')} · {formatBytes(review.linked_bytes)}
          </label>
          <p>{include ? 'Restored linked files become managed copies on the new hub.' : 'Excluded files stay on their original drive. The backup can’t recover them.'}</p>
          {#if review.linked_unavailable}
            <p role="alert">{count(review.linked_unavailable, 'linked file')} unavailable. Reconnect the drive and check again.</p>
            <button type="button" class="link" onclick={() => perform(() => reviewSettings())}>Check again</button>
          {/if}
        </div>
        <p>Only items saved to the hub are included. Drafts and unfinished transfers stay on your device.</p>
        <div class="actions">
          <button type="button" class="primary" disabled={review.linked_unavailable > 0}
            onclick={() => perform(async () => {
              if (mode === 'edit') return save();
              issued = (await issueBackupKey()).recovery_key;
              step = 'save';
            })}>
            {mode === 'edit' ? 'Save and back up' : review.legacy_available ? 'Upgrade to encrypted backups' : 'Continue'}
          </button>
        </div>
      {:else if step === 'save'}
        <BackupKey {issued} backupFolder={provider === 'folder' && localHub ? folder.trim() : undefined} onSubmit={(key) => perform(() => save(key))} />
      {:else if step === 'unlock'}
        <BackupKey onSubmit={(key) => perform(() => inspect({ ...source, recovery_key: key }))} />
        {#if info?.legacy_available || (source.active && st.legacy_available)}
          <button type="button" class="link" onclick={() => perform(() => inspect({ ...source, legacy: true }))}>View older unencrypted backups</button>
        {/if}
      {:else if step === 'points' && info}
        <BackupPoints {info} bind:selected unlocked={!info.encrypted || !!source.recovery_key}
          onUnlock={() => step = 'unlock'} onRestore={restorePoint} />
      {/if}
    </fieldset>
  {/if}
</div>
