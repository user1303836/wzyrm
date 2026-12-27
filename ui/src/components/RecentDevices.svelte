<script lang="ts">
  import { isBrowseFocus } from '../lib/inspector';
  import { copyFeedback } from '../lib/copyFeedback';
  import { channelLabel } from '../lib/channels';
  import type { Attachment, Item } from '../lib/types';
  import { copyAttachments, copyResultToast, copyTextWithFallback } from '../lib/assetActions';
  import { formatRelativeDate, formatTimeExact } from '../lib/format';
  import { openExternalUrl } from '../lib/native';
  import { itemTitle } from '../lib/quickFind';
  import { recordUsage } from '../lib/usage';
  import TransferThumbnail from './TransferThumbnail.svelte';
  import Icon from './Icon.svelte';

  let { items, onOpen, onShow, onInspect, onShare, onDownload, onSend, onToast, onConnect }: {
    items: Item[];
    onOpen: (item: Item, file: Attachment) => void;
    onShow: (item: Item) => void;
    onInspect?: (item: Item, fileId?: string) => void;
    onShare: (item: Item) => void;
    onDownload: (file: Attachment) => void;
    onSend: (item: Item, file?: Attachment) => void;
    onToast: (message: string) => void;
    onConnect: () => void;
  } = $props();

  async function copy(event: MouseEvent, item: Item, file?: Attachment) {
    const done = copyFeedback(event);
    try {
      if (file) {
        const notice = copyResultToast(await copyAttachments([file]));
        done(notice ?? undefined);
        if (notice) onToast(notice);
        return;
      }
      const text = item.body || item.links?.[0]?.url;
      if (text && await copyTextWithFallback(text, item.id)) done();
      else onToast('Could not copy this post');
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Could not copy');
    }
  }

  async function share(item: Item) {
    const url = item.links?.[0]?.url;
    const payload = url && (!item.body || item.body.trim() === url) ? { url } : { text: item.body };
    if (navigator.share && (url || item.body)) {
      try {
        await navigator.share(payload);
        recordUsage('share', item.id);
        return;
      } catch (err) {
        if (err instanceof Error && err.name === 'AbortError') return;
      }
    }
    onShare(item);
  }

  function open(item: Item, file?: Attachment) {
    if (file) return onOpen(item, file);
    const url = item.links?.[0]?.url;
    if (url) void openExternalUrl(url).catch(() => onToast('Could not open the link'));
    else onShow(item);
  }
</script>

<section aria-label="From devices" data-wzyrm-part="recent">
  <h2>From devices</h2>
  {#each items as item (item.id)}
    {#each item.attachments?.length ? item.attachments : [undefined] as file (file?.id)}
      <article data-item-id={item.id} data-attachment-id={file?.id} data-recent-file={file?.id} tabindex="-1">
        <TransferThumbnail {item} {file} size={64} onOpen={() => open(item, file)} onError={onToast} />
        <button class="summary" onfocus={e => { if (isBrowseFocus(e)) onInspect?.(item, file?.id); }}
          onclick={() => onInspect ? onInspect(item, file?.id) : open(item, file)}>
          <span class="label">{itemTitle(item, file)}</span>
          <span class="meta">{item.source_device} · {channelLabel(item.channel_slug)} · <time datetime={item.created_at} title={formatTimeExact(item.created_at)}>{formatRelativeDate(item.created_at)}</time></span>
        </button>
        <div class="actions">
          <button onclick={(e) => copy(e, item, file)}><Icon name="copy" size={15} />Copy</button>
          <button onclick={() => open(item, file)}><Icon name="external-link" size={15} />Open</button>
          {#if file}
            <button onclick={() => onDownload(file)}><Icon name="download" size={15} />Download</button>
          {:else}
            <button onclick={() => share(item)}><Icon name="share" size={15} />Share</button>
          {/if}
          <button class="send" aria-label="Send to other devices' clipboard" title="Send to other devices' clipboard"
            onclick={() => onSend(item, file)}><Icon name="monitor" size={16} /></button>
        </div>
      </article>
    {/each}
  {:else}
    <div class="empty">
      <Icon name="smartphone" size={18} />
      <p>No saves from other devices.</p>
      <button onclick={onConnect}>Connect a device</button>
    </div>
  {/each}
</section>

<style>
  section { container-type: inline-size; max-width: 860px; margin: 0 auto; color: var(--ink-primary); }
  h2 { font-size: 14px; letter-spacing: -0.015em; font-weight: 550; margin: 0 0 6px; }
  article { display: grid; grid-template-columns: auto minmax(0, 1fr) auto; align-items: center; gap: 12px; padding: 14px 0; border-bottom: 1px solid var(--border-hairline); }
  button { cursor: pointer; border-radius: var(--radius-control); }
  button:focus-visible { outline: 2px solid var(--accent); outline-offset: 1px; }
  .summary { text-align: left; min-width: 0; }
  .label { font-size: 14px; font-weight: 500; line-height: 1.35; overflow: hidden; overflow-wrap: anywhere; display: -webkit-box; -webkit-line-clamp: 2; line-clamp: 2; -webkit-box-orient: vertical; }
  .meta { display: block; margin-top: 5px; color: var(--ink-secondary); font-size: 12px; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  time { font-variant-numeric: tabular-nums; }
  .actions { display: flex; align-items: center; gap: 4px; flex-wrap: wrap; }
  .actions button, .empty button { display: flex; align-items: center; justify-content: center; gap: 6px; background: var(--bg-subtle); min-height: 34px; padding: 0 10px; font-size: 13px; font-weight: 500; }
  .actions button:hover, .empty button:hover { background: var(--bg-hover); }
  .empty { display: grid; justify-items: center; gap: 12px; color: var(--ink-secondary); font-size: 13px; text-align: center; padding: 15vh 5% 0; }
  .empty button { color: var(--ink-primary); min-height: 44px; }
  @container (max-width: 640px) {
    article { grid-template-columns: auto minmax(0, 1fr); gap: 12px; padding: 16px 0; }
    .label { font-size: 15px; }
    .actions { grid-column: 1 / -1; }
    .actions button { flex: 1; min-height: 44px; padding: 0 6px; }
    .actions .send { flex: none; min-width: 44px; }
  }
  @container (max-width: 318px) {
    .actions button:not(.send) :global(svg) { display: none; }
  }
</style>
