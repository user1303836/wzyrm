<script lang="ts">
  import ImagePreview from './ImagePreview.svelte';
  import { channelLabel } from '../lib/channels';
  import { resolveAssetUrl } from '../lib/api';
  import { formatBytes, formatMediaLength } from '../lib/format';
  import { beginNativePointerDrag, isTauri, setBrowserAttachmentDragData } from '../lib/native';
  import { matchedLink } from '../lib/quickFind';
  import { tabDumpCount } from '../lib/tabResume';
  import { articleContent, articleExcerpt, articleSource } from '../lib/article';
  import { exclusiveVideo } from '../lib/mediaPlayback';
  import type { Attachment, Item } from '../lib/types';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import AudioPlayer from './AudioPlayer.svelte';
  import FileTypeIcon from './FileTypeIcon.svelte';
  import Icon from './Icon.svelte';
  import RichText from './RichText.svelte';
  import MediaToolsPrompt from './MediaToolsPrompt.svelte';

  let { item, attachment, onSelect, onError, onDownload }: {
    item: Item;
    attachment?: Attachment;
    onSelect?: (attachment: Attachment) => void;
    onError: (message: string) => void;
    onDownload?: (attachment: Attachment) => void;
  } = $props();

  const link = $derived(matchedLink(item));
  const article = $derived(link && articleSource(link) ? articleContent(link) : null);
  const native = isTauri();

  function drag(e: PointerEvent, att: Attachment) {
    if (!att.source_offline) beginNativePointerDrag(e, () => [att], { onError });
  }
</script>

<div class="asset-preview" data-wzyrm-part="asset-preview">
  {#if attachment}
    {#key attachment.id}
      {#if attachment.source_offline}
        <div class="stage"><Icon name="hard-drive" size={18} /> Linked source is offline</div>
      {:else if attachment.kind === 'image'}
        <div class="stage">
          <ImagePreview file={attachment} draggable={!native}
            onpointerdown={(e) => drag(e, attachment!)}
            ondragstart={(e) => !native && setBrowserAttachmentDragData(e, attachment!)} />
        </div>
      {:else if attachment.kind === 'audio'}
        <div class="stage">
          <AudioPlayer compact {attachment} {item} onDragError={onError} {onDownload} />
        </div>
      {:else if attachment.kind === 'video'}
        <div class="stage">
          <!-- svelte-ignore a11y_media_has_caption -->
          <video use:exclusiveVideo controls playsinline preload="metadata" poster={resolveAssetUrl(attachment.thumb_url)}
            src={resolveAssetUrl(attachment.content_url)}></video>
        </div>
        <MediaToolsPrompt foreground missingPreview={!attachment.thumb_url || !attachment.sprite_url} />
      {:else}
        <div class="stage">
          <FileTypeIcon filename={attachment.filename} localPath={attachment.linked_path} size={82} />
        </div>
      {/if}
      <div
        role="group"
        aria-label={attachment.filename}
        class="file-caption"
        draggable={!native && !attachment.source_offline}
        onpointerdown={(e) => drag(e, attachment!)}
        ondragstart={(e) => !native && setBrowserAttachmentDragData(e, attachment!)}
      >
        <strong>{attachment.filename}</strong>
        <div class="meta">
          {#if !attachment.source_offline}<Icon name="grip" size={13} />{/if}
          <span>{attachment.metadata?.friendly_type || attachment.mime_type}</span>
          {#if attachment.width && attachment.height}<span>{attachment.width} × {attachment.height}</span>{/if}
          {#if attachment.duration_ms}<span>{formatMediaLength(attachment.duration_ms)}</span>{/if}
          {#if attachment.id !== 'region-' + item.id}<span>{formatBytes(attachment.size_bytes)}</span>{/if}
        </div>
      </div>
    {/key}
    {#if onSelect && item.attachments && item.attachments.length > 1}
      <div class="filmstrip" role="group" aria-label="Attachments">
        {#each item.attachments as file (file.id)}
          <button
            type="button"
            aria-label={`Select ${file.filename}`}
            aria-pressed={attachment.id === file.id}
            title={file.filename}
            onclick={() => onSelect?.(file)}
            draggable={!native && !file.source_offline}
            onpointerdown={(e) => drag(e, file)}
            ondragstart={(e) => !native && setBrowserAttachmentDragData(e, file)}
          >
            <AssetThumbnail {item} attachment={file} size={40} />
          </button>
        {/each}
      </div>
    {/if}
  {/if}
  {#if link}
    <div class="link-info">
      {#if link.image_url && !attachment}
        <img src={resolveAssetUrl(link.image_url)} class="link-image" alt="" draggable="false" />
      {/if}
      <a href={link.canonical_url || link.url} target="_blank" rel="noopener noreferrer">
        <Icon name="external-link" size={13} /> {link.domain}
      </a>
      <strong>{link.title || link.url}</strong>
      {#if article}
        {#if article.summary}<p>{article.summary}</p>{/if}
        <div class="meta"><Icon name="book-open" size={13} /> Archived reader</div>
        <RichText body={articleExcerpt(article.blocks)} itemId={item.id} article="preview" />
      {:else if link.description}
        <p>{link.description}</p>
      {/if}
    </div>
  {/if}
  {#if item.body && item.body !== link?.url}
    <RichText body={item.body} itemId={item.id} />
  {/if}
  {#if item.metadata?.kind === 'tab_dump'}
    <div class="meta"><Icon name="app-window" size={14} /> Tab dump
      {#if typeof item.metadata.total_tabs === 'number'}<span>{tabDumpCount(item).label}</span>{/if}
    </div>
  {/if}
  <div class="meta source">
    {#if item.channel_slug}<span>{channelLabel(item.channel_slug)}</span>{/if}
    {#if item.source_device}<span>{item.source_device}</span>{/if}
    <time datetime={item.created_at}>{new Date(item.created_at).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' })}</time>
  </div>
</div>

<style>
  .asset-preview {
    min-width: 0;
    min-height: 0;
    height: 100%;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding: 16px;
    font-size: 13px;
    color: var(--ink-primary);
    overflow-wrap: anywhere;
    background: var(--bg-canvas);
  }
  .asset-preview > * { flex-shrink: 0; }
  .stage {
    flex: 1 0 140px;
    position: relative;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    min-width: 0;
    color: var(--ink-secondary);
  }
  .stage video {
    position: absolute;
    width: 100%;
    height: 100%;
    object-fit: contain;
    border-radius: var(--radius-card);
  }
  .file-caption { cursor: grab; user-select: none; }
  .file-caption strong { display: block; font-size: 13px; }
  .meta {
    display: flex;
    align-items: baseline;
    flex-wrap: wrap;
    gap: 4px 10px;
    color: var(--ink-muted);
    font-size: 11px;
    line-height: 1.5;
    font-variant-numeric: tabular-nums;
  }
  .meta :global(svg) { align-self: center; }
  .source { margin-top: auto; padding-top: 8px; border-top: 1px solid var(--border-hairline); }
  .filmstrip { display: flex; gap: 4px; overflow-x: auto; padding: 2px; }
  .filmstrip button { border-radius: var(--radius-card); padding: 2px; cursor: pointer; }
  .filmstrip button[aria-pressed="true"] { outline: 2px solid var(--accent); }
  .link-info { display: flex; flex-direction: column; gap: 8px; }
  .link-info img { max-height: 150px; width: 100%; object-fit: contain; border-radius: var(--radius-card); }
  .link-info a { display: inline-flex; align-items: center; gap: 5px; color: var(--accent); font-size: 12px; }
  strong { font-weight: 600; font-size: 15px; letter-spacing: -0.015em; }
  p { white-space: pre-wrap; line-height: 1.55; }
  .link-info strong { text-wrap: balance; }
  .link-info p { color: var(--ink-secondary); text-wrap: pretty; }
</style>
