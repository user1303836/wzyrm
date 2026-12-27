<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { fetchChannelFolder, getEffectiveHubUrl, importChannelFolder, isLoopbackHub, setChannelFolder } from '../lib/api';
  import { folderError, folderImportSummary, type ChannelFolder } from '../lib/channelFolder';
  import { channelLabel } from '../lib/channels';
  import { showDialog } from '../lib/focus';
  import { isTauri, pickFolder } from '../lib/native';
  import type { Channel } from '../lib/types';
  import Icon from './Icon.svelte';

  let { channel, onClose, onImported }: { channel: Channel; onClose: () => void; onImported: () => void } = $props();

  const browse = isTauri() && isLoopbackHub(getEffectiveHubUrl());
  const request = new AbortController();
  let current = $state<ChannelFolder>();
  let path = $state('');
  let input = $state<HTMLInputElement>();
  let busy = $state<'load' | 'browse' | 'save' | 'unlink' | 'import' | null>(null);
  let message = $state('');
  let error = $state('');
  const bound = $derived(current?.local_folder ?? '');
  const changed = $derived(path !== bound);
  const offline = $derived(!!bound && !current?.online);

  onMount(() => {
    void run('load');
    return () => request.abort();
  });

  async function run(action: 'load' | 'browse' | 'save' | 'unlink' | 'import') {
    if (busy) return;
    busy = action;
    message = error = '';
    const { signal } = request;
    try {
      if (action === 'browse') {
        const selected = await pickFolder('Choose a folder for ' + channelLabel(channel));
        if (selected && !signal.aborted) path = selected;
      } else if (action === 'import') {
        const result = await importChannelFolder(channel.id, signal);
        if (signal.aborted) return;
        message = folderImportSummary(result);
        if (result.imported) onImported();
      } else {
        const folder = action === 'load'
          ? await fetchChannelFolder(channel.id, signal)
          : await setChannelFolder(channel.id, action === 'unlink' ? null : path, signal);
        if (signal.aborted) return;
        current = folder;
        path = folder.local_folder;
        if (action === 'unlink') message = 'Folder unlinked. Your files and posts are unchanged.';
        if (action === 'save') message = 'Folder linked. Existing posts are unchanged.';
      }
    } catch (err) {
      if (!signal.aborted) error = folderError(err);
    } finally {
      busy = null;
      await tick();
      if (!signal.aborted && input && action !== 'import') {
        input.focus({ preventScroll: true });
        if (!error) {
          input.setSelectionRange(path.length, path.length);
          input.scrollLeft = input.scrollWidth;
        }
      }
    }
  }

  function submit(event: SubmitEvent) {
    event.preventDefault();
    if (changed && path.trim()) void run('save');
    else if (offline) void run('load');
    else if (bound && !busy) onClose();
  }
</script>

<dialog use:showDialog={onClose} aria-labelledby="folder-title" data-wzyrm-part="modal" data-wzyrm-kind="channel-folder"
  oncancel={event => { event.preventDefault(); onClose(); }}>
  <form onsubmit={submit}>
    <header data-tauri-drag-region>
      <Icon name="folder-open" size={17} />
      <h2 id="folder-title" data-tauri-drag-region>Local folder for {channelLabel(channel)}</h2>
      <button type="button" class="close" aria-label="Close" onclick={onClose}><Icon name="x" size={15} /></button>
    </header>
    {#if current}
      <p id="folder-help">New attachments save directly to this folder, even from other devices. Notes stay in wzyrm.</p>
      <label for="folder-path">{browse ? 'Folder on this computer' : 'Folder path on the hub computer'}</label>
      <div class="path">
        <input id="folder-path" type="text" autocomplete="off" autocapitalize="off" spellcheck={false}
          bind:this={input} bind:value={path} title={path || undefined} readonly={!!busy} placeholder="Enter a full folder path"
          aria-describedby="folder-help" aria-invalid={error && changed ? 'true' : undefined}
          oninput={() => { message = error = ''; }} />
        {#if browse}
          <button type="button" class="bordered" disabled={!!busy} onclick={() => run('browse')}>Browse…</button>
        {/if}
      </div>
      {#if offline && !changed}
        <p class="offline" role="status"><Icon name="alert-circle" size={14} />Folder unavailable. Reconnect the drive on the hub.</p>
      {:else if bound && !changed}
        <div class="import">
          <button type="button" class="bordered" disabled={!!busy} onclick={() => run('import')}>
            <Icon name="plus" size={14} />{busy === 'import' ? 'Importing…' : 'Import existing files'}
          </button>
          <p>Files stay in place. Subfolders and previously linked files are skipped.</p>
        </div>
      {:else if bound}
        <p class="hint">Changing the folder keeps existing files and posts in place.</p>
      {/if}
    {:else if busy}
      <p role="status">Checking the folder…</p>
    {/if}
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    {#if message}<p class="summary" role="status">{message}</p>{/if}
    <footer>
      {#if bound && !changed}
        <button type="button" class="unlink" disabled={!!busy} onclick={() => run('unlink')}>Unlink folder</button>
      {:else}
        <button type="button" onclick={onClose}>Cancel</button>
      {/if}
      {#if !current || (offline && !changed)}
        <button type="button" class="primary" disabled={!!busy} onclick={() => run('load')}>Check again</button>
      {:else if bound && !changed}
        <button type="button" class="primary" onclick={onClose}>{busy === 'import' ? 'Stop import' : 'Done'}</button>
      {:else}
        <button type="submit" class="primary" disabled={!!busy || !path.trim()}>
          {busy === 'save' ? 'Saving…' : bound ? 'Update folder' : 'Bind folder'}
        </button>
      {/if}
    </footer>
  </form>
</dialog>

<style>
  dialog {
    margin: auto;
    padding: 0;
    width: min(448px, calc(100vw - 24px));
    max-height: calc(100dvh - 24px);
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-overlay);
    background: var(--bg-elevated);
    color: var(--ink-primary);
    box-shadow: var(--shadow-popover);
  }
  dialog::backdrop { background: var(--bg-overlay); }
  form { padding: 16px 18px 14px; }
  header, .path, footer, button, .offline { display: flex; align-items: center; gap: 8px; }
  header { margin-bottom: 8px; }
  h2 { flex: 1; font-size: 15px; font-weight: 600; line-height: 1.3; letter-spacing: -0.015em; overflow-wrap: anywhere; }
  p { color: var(--ink-secondary); font-size: 13px; line-height: 1.45; }
  label { display: block; margin: 16px 0 6px; font-size: 12px; font-weight: 500; }
  input {
    flex: 1; min-width: 0; height: 34px; padding: 0 9px;
    border: 1px solid var(--border-strong); border-radius: var(--radius-card);
    background: var(--bg-canvas); font-size: 13px; color: var(--ink-primary);
  }
  input:focus { border-color: var(--accent); }
  .import { margin-top: 16px; display: flex; gap: 12px; align-items: center; }
  .import p, .hint, .offline, .error, .summary { font-size: 12px; }
  .hint, .offline, .error, .summary { margin-top: 10px; }
  .error { color: var(--status-danger-ink); }
  .offline { color: var(--status-warn-ink); }
  .summary { color: var(--ink-primary); font-variant-numeric: tabular-nums; }
  footer { justify-content: flex-end; margin-top: 18px; }
  button {
    flex: none; gap: 6px; min-height: 30px; padding: 0 11px; border-radius: var(--radius-control);
    color: var(--ink-secondary); font-size: 12px; font-weight: 500; cursor: pointer;
  }
  .close { padding: 0 6px; margin: -3px -5px -3px 0; }
  .unlink { margin-right: auto; margin-left: -10px; }
  .bordered { color: var(--ink-primary); border: 1px solid var(--border-subtle); }
  button:enabled:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .primary { background: var(--action-primary-bg); color: var(--action-primary-ink); }
  .primary:enabled:hover { background: var(--action-primary-hover); color: var(--action-primary-ink); }
  button:disabled { background: var(--bg-subtle); color: var(--ink-secondary); cursor: default; }
  @media (max-width: 440px) {
    .import { flex-direction: column; align-items: flex-start; gap: 6px; }
    input { font-size: 16px; }
  }
  @media (pointer: coarse) {
    button, input { min-height: 44px; }
    .close { padding: 0 12px; }
  }
</style>
