<script lang="ts">
  import { onDestroy } from 'svelte';
  import { copyTextWithFallback } from '../lib/assetActions';
  import { autofocus } from '../lib/focus';
  import { isTauri, saveBackupKey } from '../lib/native';
  import Icon from './Icon.svelte';

  let { issued = '', backupFolder, onSubmit }: {
    issued?: string;
    backupFolder?: string;
    onSubmit: (key: string) => void;
  } = $props();

  let saved = $state(false);
  let copied = $state(false);
  let entered = $state('');
  let error = $state('');
  let savedFile = $state('');
  let saving = $state(false);
  let fileInput = $state<HTMLInputElement>();
  let downloadUrl = '';
  let revokeTimer: ReturnType<typeof setTimeout>;

  function release() {
    clearTimeout(revokeTimer);
    if (downloadUrl) URL.revokeObjectURL(downloadUrl);
    downloadUrl = '';
  }
  onDestroy(release);

  async function download() {
    error = savedFile = '';
    if (isTauri()) {
      saving = true;
      try {
        savedFile = await saveBackupKey(issued, backupFolder) || '';
      } catch (err) {
        error = typeof err === 'string' ? err : 'Couldn’t save the recovery key. Copy it into a password manager.';
      } finally {
        saving = false;
      }
      return;
    }
    release();
    const link = document.createElement('a');
    link.download = 'wzyrm-recovery-key.txt';
    downloadUrl = URL.createObjectURL(new Blob([issued + '\n'], { type: 'text/plain' }));
    link.href = downloadUrl;
    document.body.appendChild(link);
    link.click();
    link.remove();
    revokeTimer = setTimeout(release, 30_000);
  }

  async function copy() {
    copied = await copyTextWithFallback(issued);
    error = copied ? '' : 'Select the key and copy it to your password manager.';
  }

  async function readKey() {
    if (!fileInput) return;
    const file = fileInput.files?.[0];
    fileInput.value = '';
    if (!file) return;
    entered = '';
    try {
      const key = file.size <= 256 ? (await file.text()).trim() : '';
      if (!/^WZYRM-[A-Z2-7-]+$/i.test(key)) {
        error = 'Choose the recovery key file downloaded from wzyrm.';
        return;
      }
      entered = key;
      error = '';
    } catch {
      error = 'Couldn’t read that file. Paste the recovery key instead.';
    }
  }
</script>

{#if issued}
  <h3>Save your recovery key</h3>
  <p>Keep this key in a password manager or on another drive. Without it you can’t restore on a new computer, even if you sign in to your cloud account.</p>
  <code class="font-mono-meta">{issued}</code>
  <div class="actions">
    <button type="button" onclick={copy}><Icon name={copied ? 'check' : 'copy'} size={14} />{copied ? 'Copied' : 'Copy'}</button>
    <button type="button" disabled={saving} onclick={download}><Icon name="download" size={14} />Download key file</button>
  </div>
  {#if savedFile}<p role="status">Saved {savedFile} in the folder you chose.</p>{/if}
  <label class="choice">
    <input type="checkbox" bind:checked={saved} />
    I saved this recovery key somewhere separate from my backup
  </label>
  <div class="actions">
    <button type="button" class="primary" disabled={!saved || saving} onclick={() => onSubmit(issued)}>Start first backup</button>
  </div>
{:else}
  <h3>Unlock your backup</h3>
  <p>Enter the recovery key you saved when you set up backups, or open your key file.</p>
  <form onsubmit={(e) => { e.preventDefault(); if (entered.trim()) onSubmit(entered.trim()); }}>
    <input aria-label="Recovery key" type="password" autocomplete="off" spellcheck="false" maxlength="256"
      placeholder="WZYRM-…" use:autofocus={'select'} bind:value={entered} oninput={() => error = ''} />
    <input type="file" hidden accept=".txt,text/plain" bind:this={fileInput} onchange={readKey} />
    <div class="actions">
      <button type="submit" class="primary" disabled={!entered.trim()}>Unlock backup</button>
      <button type="button" onclick={() => fileInput?.click()}><Icon name="file-text" size={14} />Open key file</button>
    </div>
  </form>
{/if}
{#if error}<p role="alert">{error}</p>{/if}

<style>
  code {
    display: block;
    user-select: all;
    font-size: 13px;
    line-height: 1.7;
    padding: 12px;
    background: var(--bg-subtle);
    border-radius: 8px;
    overflow-wrap: anywhere;
  }
</style>
