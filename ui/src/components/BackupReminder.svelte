<script lang="ts">
  import { onMount } from 'svelte';
  import { getBackupStatus } from '../lib/api';
  import type { BackupStatus } from '../lib/types';
  import Icon from './Icon.svelte';

  let { libraryId, liveBackupStatus, onSetup }: {
    libraryId: string;
    liveBackupStatus: BackupStatus | null;
    onSetup: () => void;
  } = $props();

  const preference = $derived('wzyrm.backupReminder.' + libraryId);
  let dismissed = $state(false);
  let needsBackup = $state(false);
  let loaded = $state(false);

  onMount(() => {
    try { dismissed = localStorage.getItem(preference) === 'dismissed'; } catch {}
    if (!dismissed) {
      void getBackupStatus().then(s => {
        needsBackup = !s.destination;
        loaded = true;
      }).catch(() => {});
    }
  });

  $effect(() => {
    if (loaded && liveBackupStatus?.library_id === libraryId) needsBackup = !liveBackupStatus.destination;
  });

  function dismiss() {
    dismissed = true;
    try { localStorage.setItem(preference, 'dismissed'); } catch {}
  }
</script>

{#if needsBackup && !dismissed}
  <aside class="flex items-center gap-x-3 gap-y-1 px-4 py-2 flex-wrap shrink-0 text-xs border-b border-[var(--border-hairline)] bg-[var(--bg-subtle)]">
    <Icon name="shield" size={16} />
    <div class="flex-1 min-w-44">
      <div class="font-medium">Keep a copy of your library somewhere safe</div>
      <div class="text-[var(--ink-secondary)]">Recover your notes and files if you lose this computer.</div>
    </div>
    <button type="button" class="font-medium text-[var(--accent)] hover:underline cursor-pointer py-1" onclick={onSetup}>Set up backups</button>
    <button type="button" class="text-[var(--ink-secondary)] hover:underline cursor-pointer py-1" onclick={dismiss}>Maybe later</button>
  </aside>
{/if}
