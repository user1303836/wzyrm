<script lang="ts">
  import { copyFeedback } from '../lib/copyFeedback';
  import { autofocus, showDialog } from '../lib/focus';
  import { onMount } from 'svelte';
  import { fetchItem, fetchShareStatus, getEffectiveHubUrl, HttpError, sendToClipboard } from '../lib/api';
  import { copyAttachments, copyTextWithFallback, createDayShare, exportShareSelection } from '../lib/assetActions';
  import { formatBytes, formatTimeExact } from '../lib/format';
  import { isTauri } from '../lib/native';
  import { getStoredLibraryId } from '../lib/offline';
  import { previewText, sharePreview } from '../lib/sharePreview';
  import { formatShareExpiry, shareFallbackActions, shareReachability } from '../lib/shareReachability';
  import { recordFiles, recordUsage } from '../lib/usage';
  import { shareGrants, type ShelfTarget } from '../lib/shelf';
  import type { Item, ShareStatus, StatusResponse } from '../lib/types';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import Icon from './Icon.svelte';

  let { targets, status, onClose, onCopied, onSent }: {
    targets: ShelfTarget[];
    status?: StatusResponse | null;
    onClose: () => void;
    onCopied: () => void;
    onSent: () => void;
  } = $props();

  let include = $state(false);
  let includeBody = $state(false);
  let live = $state(false);
  let pending = $state('');
  let error = $state('');
  let notice = $state('');
  let url = $state('');
  let expires = $state(new Date(Date.now() + 86400000));
  let sources = $state.raw<Item[]>([]);
  let checkedStatus = $state.raw<ShareStatus | null>(null);
  let checking = $state(true);
  const controller = new AbortController();
  const reach = $derived(shareReachability(checkedStatus ?? status, getEffectiveHubUrl()));
  const canLink = $derived(reach.canCreateLink && !!checkedStatus?.hub.share_snapshots);
  const grants = $derived(shareGrants(targets, include));
  const preview = $derived(sharePreview(sources, grants, includeBody));
  const files = $derived(preview.flatMap(row => row.files));
  const text = $derived(previewText(preview));
  const fallback = $derived(shareFallbackActions(files.length, !!text, isTauri() ||
    (files.length === 1 && files[0].kind === 'image' && typeof ClipboardItem !== 'undefined' && !!navigator.clipboard?.write)));
  const hasNote = $derived(preview.some(({ item }) => !!item.body && !grants.item_ids.includes(item.id)));
  const hasSiblings = $derived(preview.some(({ item }) => !grants.item_ids.includes(item.id) &&
    (item.attachments?.some((file) => !grants.attachment_ids.includes(file.id)) || item.links?.length)));
  const shareable = $derived(files.length > 0 || !!text);

  async function loadPreview() {
    const ids = [...new Set(targets.map(target => target.item_id))];
    try {
      const items = await Promise.all(ids.map(id => fetchItem(id, controller.signal)));
      if (controller.signal.aborted) return;
      for (const { item_id, attachment_id } of targets) {
        if (attachment_id && !items.find(item => item.id === item_id)?.attachments?.some(file => file.id === attachment_id)) {
          throw new Error();
        }
      }
      sources = items;
    } catch {
      if (!controller.signal.aborted) error = 'Some of these files or posts are unavailable. Check your selection.';
    }
  }

  async function checkAccess() {
    try {
      const result = await fetchShareStatus(controller.signal);
      if (!controller.signal.aborted) checkedStatus = result;
      return !controller.signal.aborted;
    } catch {
      checkedStatus = null;
      if (!controller.signal.aborted) error = 'Could not check link access. Reopen Share to try again.';
      return false;
    }
  }

  onMount(() => {
    void loadPreview();
    void checkAccess().finally(() => checking = false);
    const timer = setInterval(() => {
      if (!url && !pending) expires = new Date(Date.now() + 86400000);
    }, 60000);
    return () => {
      controller.abort();
      clearInterval(timer);
    };
  });

  async function localAction(action: 'files' | 'text' | 'export', event: MouseEvent) {
    if (pending || !shareable) return;
    const done = copyFeedback(event);
    pending = action;
    error = notice = '';
    try {
      if (action === 'export') notice = await exportShareSelection(preview);
      else {
        if (action === 'files') notice = await copyAttachments(files, 'exact');
        else {
          if (!await copyTextWithFallback(text)) throw new Error('Could not copy text. Export the selection instead.');
          for (const row of preview) if (previewText([row])) recordUsage('copy', row.item.id);
          notice = 'Text copied';
        }
        done();
      }
    } catch (err) {
      error = err instanceof Error ? err.message : 'Could not share this selection.';
    } finally {
      pending = '';
    }
  }

  async function send() {
    if (pending || include || includeBody || preview.length !== 1) return;
    pending = 'send';
    error = '';
    const library = getStoredLibraryId();
    try {
      const ids = grants.attachment_ids;
      const target = preview[0];
      await sendToClipboard(target.item.id, ids.length ? ids : undefined);
      if (target.files.length) recordFiles('copy', target.files, library);
      else recordUsage('copy', target.item.id, undefined, library);
      onClose();
      onSent();
    } catch (err) {
      error = err instanceof Error ? err.message : 'Could not send to your devices.';
    } finally {
      pending = '';
    }
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (pending || !canLink || !shareable || url) return;
    const done = copyFeedback(e.submitter);
    const library = getStoredLibraryId();
    const shared = preview;
    pending = 'link';
    error = '';
    try {
      const reviewed = reach;
      if (!await checkAccess()) return;
      if (!canLink || reviewed.baseUrl !== reach.baseUrl || reviewed.tier !== reach.tier) {
        error = 'Link access changed. Check who can open this before sharing.';
        return;
      }
      const result = await createDayShare({
        ...grants, include_body: includeBody || include, live,
        preview: shared.map(row => row.approval), expires_at: expires.toISOString()
      }, reach);
      for (const { item, files } of shared) {
        if (files.length) recordFiles('share', files, library);
        else recordUsage('share', item.id, undefined, library);
      }
      if (result.copied) { onClose(); done(); onCopied(); }
      else {
        url = result.url;
        expires = new Date(result.expiresAt);
      }
    } catch (err) {
      if (err instanceof HttpError && (err.status === 409 || err.status === 404)) {
        sources = [];
        error = 'The selection changed. Check the refreshed preview before creating a link.';
        await loadPreview();
      } else error = err instanceof Error ? err.message : 'Could not create a link.';
    } finally {
      pending = '';
    }
  }
</script>

<dialog data-wzyrm-part="share-dialog" use:showDialog={() => { if (!pending) onClose(); }} aria-label="Share"
  oncancel={(e) => { if (pending) e.preventDefault(); else onClose(); }}>
  <form onsubmit={submit}>
    <header data-tauri-drag-region><Icon name="share" size={16} /> {canLink ? 'Share for 24 hours' : 'Share'}</header>
    <section aria-live="polite">
      <h3>Who can open this?</h3>
      {#if checking}
        <p>Checking link access…</p>
      {:else if checkedStatus}
        <div>{reach.audience}</div>
        {#if canLink}
          <p>{reach.online}</p>
          <p>Expires <time datetime={expires.toISOString()} title={formatTimeExact(expires.toISOString())}>{formatShareExpiry(expires)}</time></p>
        {:else if !reach.canCreateLink}
          <p>For web links, choose <strong>Add a device</strong> in the sidebar and set up Wi-Fi or Tailscale.</p>
        {:else}
          <p>Update your hub to share snapshots. You can still copy or export this selection.</p>
        {/if}
      {:else}
        <p>Link access is unavailable. You can still copy or export this selection.</p>
      {/if}
    </section>
    <section>
      <h3>{canLink ? 'Recipient preview' : 'Selection'}</h3>
      <div class="preview">
        {#each preview as {item, files, approval} (item.id)}
          <div class="post">
            {#if canLink && (files.length || approval.body || approval.links.length)}
              <time class="saved" datetime={approval.created_at}>{formatTimeExact(approval.created_at)}</time>
            {/if}
            {#if approval.body}<div class="note">{approval.body}</div>{/if}
            {#each files as attachment (attachment.id)}
              <div class="file">
                <AssetThumbnail {item} {attachment} size={preview.length === 1 && files.length === 1 ? 48 : 30} />
                <span>{attachment.filename}</span>
                <span class="size">{formatBytes(attachment.size_bytes)}</span>
              </div>
            {/each}
            {#each approval.links as link}
              <div class="source">
                {#if link.domain}<p>{link.domain}</p>{/if}
                <div>{link.title || link.url}</div>
                {#if link.title && link.title !== link.url}<p>{link.url}</p>{/if}
                {#if link.description}<p>{link.description}</p>{/if}
              </div>
            {/each}
            {#if !files.length && !approval.body && !approval.links.length}
              <p>References stay private.</p>
            {/if}
          </div>
        {:else}
          {#if !error}<p>Loading preview…</p>{/if}
        {/each}
      </div>
    </section>
    {#if grants.attachment_ids.length}
      {#if hasNote}
        <label><input type="checkbox" checked={includeBody || include} onchange={(e) => includeBody = e.currentTarget.checked}
          disabled={include || !!pending || !!url} /> Include post note</label>
      {/if}
      {#if hasSiblings}
        <label><input type="checkbox" bind:checked={include} disabled={!!pending || !!url} /> Include entire post and all files</label>
      {/if}
    {/if}
    {#if canLink}
      <section class="mode">
        <h3>{live ? 'Live' : 'Snapshot'}</h3>
        {#if !live}
          <p>Shares a frozen copy of what's shown above. Later edits stay private.</p>
        {:else if preview.some(row => row.whole)}
          <p>Edits and new files on shared posts will be visible through this link.</p>
        {:else}
          <p>Updates to the selection will be visible. Other files stay private.</p>
        {/if}
        <label><input type="checkbox" bind:checked={live} disabled={!!pending || !!url} />
          Update link when I edit {preview.length > 1 ? 'these posts' : 'this post'}</label>
      </section>
    {/if}
    {#if error}<p role="alert">{error}</p>{/if}
    {#if notice}<p role="status">{notice}</p>{/if}
    {#if url}<input use:autofocus={'select'} class="link" aria-label="Share link" readonly value={url} onfocus={(e) => e.currentTarget.select()} />{/if}
    <footer>
      <button type="button" disabled={!!pending} onclick={onClose}>{url ? 'Done' : 'Cancel'}</button>
      {#if !url && canLink}
        <button type="submit" class="primary" disabled={!!pending || !shareable}>{pending === 'link' ? 'Creating…' : 'Create link'}</button>
      {:else if !checking && !url && fallback.exportSelection}
        {#if fallback.copyText}
          <button type="button" disabled={!!pending} onclick={(e) => localAction('text', e)}>Copy text</button>
        {/if}
        {#if fallback.copyFiles}
          <button type="button" disabled={!!pending} onclick={(e) => localAction('files', e)}>{fallback.copyFiles}</button>
        {/if}
        <button type="button" class="primary" disabled={!!pending} onclick={(e) => localAction('export', e)}>
          {pending === 'export' ? 'Exporting…' : 'Export selection'}
        </button>
      {/if}
    </footer>
    {#if !url && !include && !includeBody && preview.length === 1 && shareable}
      <button class="handoff" type="button" disabled={!!pending} onclick={send}>
        <Icon name="monitor" size={16} />Send to other devices' clipboard
      </button>
    {/if}
  </form>
</dialog>

<style>
  dialog { margin: auto; max-width: 96vw; max-height: 96dvh; background: var(--bg-elevated); border: 1px solid var(--border-subtle); border-radius: var(--radius-overlay); box-shadow: var(--shadow-popover); color: var(--ink-primary); }
  dialog::backdrop { background: var(--bg-overlay); }
  form { width: min(426px, 94vw); display: grid; grid-template-columns: minmax(0, 1fr); gap: 12px; padding: 18px; font-size: 13px; }
  header, footer, label, .file { display: flex; align-items: center; gap: 8px; min-width: 0; }
  header { font-size: 15px; font-weight: 600; letter-spacing: -0.015em; }
  h3, strong { font-weight: 500; }
  h3 { margin-bottom: 3px; }
  p { color: var(--ink-secondary); font-size: 12px; text-wrap: pretty; }
  label { cursor: pointer; font-size: 12.5px; }
  input { accent-color: var(--accent); }
  .mode label { margin-top: 8px; }
  .preview { max-height: 32dvh; overflow: auto; border-block: 1px solid var(--border-hairline); }
  .post { padding: 4px 0; overflow-wrap: anywhere; }
  .post + .post { border-top: 1px solid var(--border-hairline); }
  .file, .note, .source { padding: 4px 0; }
  .note { white-space: pre-wrap; }
  time, .size { font-variant-numeric: tabular-nums; }
  .saved, .size { font-family: var(--font-mono); font-size: 11px; color: var(--ink-muted); }
  .size { flex: none; margin-left: auto; }
  .link { padding: 6px; border: 1px solid var(--border-strong); border-radius: var(--radius-card); }
  footer { justify-content: end; flex-wrap: wrap; gap: 4px; }
  button { cursor: pointer; padding: 6px 9px; border-radius: var(--radius-control); }
  button:hover { background: var(--bg-hover); }
  .primary { background: var(--action-primary-bg); color: var(--action-primary-ink); }
  .primary:hover { background: var(--action-primary-hover); }
  button:disabled { cursor: default; opacity: .6; }
  .handoff { display: none; }
  @media (max-width: 767px), (pointer: coarse) {
    .handoff { display: flex; align-items: center; justify-content: center; gap: 8px; background: var(--bg-subtle); }
    button { min-height: 44px; }
  }
  @media (max-height: 420px) {
    form { gap: 6px; padding: 9px 14px; }
    .preview { max-height: 26dvh; }
  }
</style>
