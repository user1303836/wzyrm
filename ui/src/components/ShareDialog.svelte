<script lang="ts">
  import { copyFeedback } from '../lib/copyFeedback';
  import { autofocus, showDialog } from '../lib/focus';
  import { onMount } from 'svelte';
  import { fetchItem, sendToClipboard } from '../lib/api';
  import { createDayShare } from '../lib/assetActions';
  import { getStoredLibraryId } from '../lib/offline';
  import { recordFiles, recordUsage } from '../lib/usage';
  import { shareGrants, type ShelfTarget } from '../lib/shelf';
  import type { Item, StatusResponse } from '../lib/types';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import Icon from './Icon.svelte';

  let { targets, status, onClose, onCopied, onSent }: {
    targets: ShelfTarget[];
    status?: StatusResponse | null;
    onClose: () => void;
    onCopied: () => void;
    onSent: () => void;
  } = $props();

  let dialog: HTMLDialogElement;
  let include = $state(false);
  let includeBody = $state(false);
  let pending = $state(false);
  let error = $state('');
  let url = $state('');
  let sources = $state.raw<Item[]>([]);
  const grants = $derived(shareGrants(targets, include));
  const preview = $derived(sources.map((item) => {
    const whole = include || grants.item_ids.includes(item.id);
    return {
      item, whole,
      files: item.attachments?.filter((file) => whole || grants.attachment_ids.includes(file.id)) ?? []
    };
  }));

  const hasNote = $derived(preview.some(({ item }) => !!item.body && !grants.item_ids.includes(item.id)));
  const hasSiblings = $derived(preview.some(({ item }) => !grants.item_ids.includes(item.id) &&
    (item.attachments?.some((file) => !grants.attachment_ids.includes(file.id)) || item.links?.length)));
  const shareable = $derived(preview.some(({ whole, files, item }) =>
    files.length || (whole && (item.body || item.links?.length))));

  onMount(() => {
    const controller = new AbortController();
    const ids = [...new Set(targets.map((target) => target.item_id))];
    void Promise.all(ids.map((id) => fetchItem(id, controller.signal))).then((items) => {
      if (controller.signal.aborted) return;
      for (const { item_id, attachment_id } of targets) {
        if (attachment_id && !items.find((item) => item.id === item_id)?.attachments?.some((file) => file.id === attachment_id)) {
          throw new Error();
        }
      }
      sources = items;
    }).catch(() => {
      if (!controller.signal.aborted) error = 'Some of these files or posts are unavailable. Check your selection.';
    });
    return () => controller.abort();
  });

  async function send() {
    if (pending || include || includeBody || preview.length !== 1) return;
    pending = true;
    error = '';
    const library = getStoredLibraryId();
    try {
      const files = grants.attachment_ids;
      const target = preview[0];
      await sendToClipboard(target.item.id, files.length ? files : undefined);
      if (target.files.length) recordFiles('copy', target.files, library);
      else recordUsage('copy', target.item.id, undefined, library);
      onClose();
      onSent();
    } catch (err) {
      error = err instanceof Error ? err.message : 'Could not send to your devices.';
    } finally {
      pending = false;
    }
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (pending || !shareable) return;
    const done = copyFeedback(e.submitter);
    const library = getStoredLibraryId();
    const shared = preview;
    pending = true;
    error = '';
    try {
      const result = await createDayShare({ ...grants, include_body: includeBody || include }, status);
      for (const { item, files } of shared) {
        if (files.length) recordFiles('share', files, library);
        else recordUsage('share', item.id, undefined, library);
      }
      if (result.copied) { onClose(); done(); onCopied(); }
      else url = result.url;
    } catch (err) {
      error = err instanceof Error ? err.message : 'Could not create a link.';
    } finally {
      pending = false;
    }
  }
</script>

<dialog bind:this={dialog} use:showDialog aria-label="Share for 24 hours"
  oncancel={(e) => { if (pending) e.preventDefault(); else onClose(); }}
  onpointerdown={(e) => { if (e.target === dialog && !pending) onClose(); }}>
  <form onsubmit={submit}>
    <header><Icon name="share" size={16} /> Share for 24 hours</header>
    <p>Recipient preview</p>
    <div class="preview">
      {#each preview as {item, whole, files} (item.id)}
        {#if (whole || includeBody) && item.body}<div class="note">{item.body}</div>{/if}
        {#if whole}
          {#each item.links ?? [] as link (link.id)}
            <div class="note">{link.title || link.url}</div>
          {/each}
        {/if}
        {#each files as attachment (attachment.id)}
          <div class="file">
            <AssetThumbnail {item} {attachment} size={preview.length === 1 && files.length === 1 ? 54 : 30} />
            <span>{attachment.filename}</span>
          </div>
        {/each}
        {#if !files.length && !item.body && !item.links?.length}
          <p>References stay private.</p>
        {/if}
      {:else}
        {#if !error}<p>Loading preview…</p>{/if}
      {/each}
    </div>
    {#if grants.attachment_ids.length}
      {#if hasNote}
        <label><input type="checkbox" checked={includeBody || include} onchange={(e) => includeBody = e.currentTarget.checked}
          disabled={include || pending || !!url} /> Include post note</label>
      {/if}
      {#if hasSiblings}
        <label><input type="checkbox" bind:checked={include} disabled={pending || !!url} /> Include entire post and all files</label>
      {/if}
    {/if}
    {#if error}<p role="alert">{error}</p>{/if}
    {#if url}<input use:autofocus={'select'} class="link" aria-label="Share link" readonly value={url} onfocus={(e) => e.currentTarget.select()} />{/if}
    <footer>
      <button type="button" disabled={pending} onclick={onClose}>{url ? 'Done' : 'Cancel'}</button>
      {#if !url}
        <button type="submit" class="primary" disabled={pending || !shareable}>{pending ? 'Creating…' : 'Create link'}</button>
      {/if}
    </footer>
    {#if !url && !include && !includeBody && preview.length === 1 && shareable}
      <button class="handoff" type="button" disabled={pending} onclick={send}>
        <Icon name="monitor" size={16} />Send to other devices' clipboard
      </button>
    {/if}
  </form>
</dialog>

<style>
  dialog { margin: auto; max-width: 96vw; max-height: 96dvh; background: var(--bg-elevated); border: 1px solid var(--border-subtle); border-radius: var(--radius-overlay); box-shadow: var(--shadow-popover); color: var(--ink-primary); }
  dialog::backdrop { background: var(--bg-overlay); }
  form { width: min(390px, 94vw); display: grid; gap: 12px; padding: 18px; font-size: 13px; }
  header, footer, label, .file { display: flex; align-items: center; gap: 8px; min-width: 0; }
  header { font-size: 15px; font-weight: 600; letter-spacing: -0.015em; }
  p, label { color: var(--ink-secondary); font-size: 12px; }
  label { cursor: pointer; }
  input { accent-color: var(--accent); }
  .preview { max-height: 43dvh; overflow: auto; border-block: 1px solid var(--border-hairline); padding: 6px 0; }
  .file, .note { padding: 4px 0; overflow-wrap: anywhere; }
  .note { white-space: pre-wrap; }
  .link { padding: 6px; border: 1px solid var(--border-strong); }
  footer { justify-content: end; }
  button { cursor: pointer; padding: 6px 12px; border-radius: var(--radius-control); }
  button:hover { background: var(--bg-hover); }
  .primary { background: var(--action-primary-bg); color: var(--action-primary-ink); }
  .primary:hover { background: var(--action-primary-hover); }
  button:disabled { cursor: default; opacity: .6; }
  .handoff { display: none; }
  @media (max-width: 767px), (pointer: coarse) {
    .handoff { display: flex; align-items: center; justify-content: center; gap: 8px; background: var(--bg-subtle); }
    button { min-height: 44px; }
  }
  @media (max-height: 285px) {
    form { gap: 6px; padding: 9px 14px; }
    .preview { max-height: 26dvh; }
    form > p:first-of-type { display: none; }
  }
</style>
