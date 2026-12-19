<script lang="ts">
  import { resolveAssetUrl } from '../lib/api';
  import { isMeaningfulFigureCaption } from '../lib/article';
  import { safeExternalLink } from '../lib/externalLink';
  import { escape, showDialog } from '../lib/focus';
  import type { LinkMedia } from '../lib/types';
  import Icon from './Icon.svelte';

  let {
    media,
    alt = '',
    sourceUrl = '',
    onClose
  }: {
    media: LinkMedia;
    alt?: string;
    sourceUrl?: string;
    onClose: () => void;
  } = $props();

  let actualSize = $state(false);
  let naturalWidth = $state(0);
  let naturalHeight = $state(0);

  const src = $derived(resolveAssetUrl(media.blob_url));
  const needsMat = $derived(Boolean(media.transparent || media.mime_type === 'image/svg+xml'));
  const title = $derived(isMeaningfulFigureCaption(alt) ? alt.trim() : 'Figure');
  const dims = $derived.by(() => {
    const w = media.width || naturalWidth;
    const h = media.height || naturalHeight;
    return w > 0 && h > 0 ? `${w} × ${h}` : '';
  });
  const safeSource = $derived(sourceUrl && safeExternalLink(sourceUrl) ? sourceUrl : '');
</script>

<dialog
  class="figure-zoom-dialog"
  data-wzyrm-part="figure-zoom"
  use:showDialog={onClose}
  use:escape={onClose}
  aria-label={title}
  oncancel={(e) => {
    e.preventDefault();
    onClose();
  }}
>
  <div class="shell">
    <header data-tauri-drag-region>
      <div class="title-group">
        <span class="title">{title}</span>
        {#if dims}
          <span class="dims font-mono-meta">{dims}</span>
        {/if}
      </div>
      <div class="actions">
        <button
          type="button"
          class="action-btn"
          aria-pressed={actualSize}
          onclick={() => { actualSize = !actualSize; }}
          title={actualSize ? 'Fit to window' : 'View actual size'}
        >
          <Icon name={actualSize ? 'zoom-out' : 'zoom-in'} size={13} />
          <span>{actualSize ? 'Fit' : '100%'}</span>
        </button>
        {#if safeSource}
          <a
            href={safeSource}
            target="_blank"
            rel="noopener noreferrer"
            class="action-btn"
            title="Open original image source"
          >
            <Icon name="external-link" size={12} />
            <span>Source</span>
          </a>
        {/if}
        <button
          type="button"
          class="close-btn"
          aria-label="Close figure preview"
          data-shortcut="Esc"
          onclick={onClose}
        >
          <Icon name="x" size={15} />
        </button>
      </div>
    </header>

    <div class="stage" class:actual={actualSize}>
      <button
        type="button"
        class="stage-frame"
        class:has-mat={needsMat}
        class:actual={actualSize}
        onclick={() => { actualSize = !actualSize; }}
        aria-label={actualSize ? 'Fit image to window' : 'Zoom image to actual size'}
      >
        <img
          {src}
          alt={alt || ''}
          draggable="false"
          onload={(e) => {
            const el = e.currentTarget as HTMLImageElement;
            naturalWidth = el.naturalWidth;
            naturalHeight = el.naturalHeight;
          }}
        />
      </button>
    </div>
  </div>
</dialog>

<style>
  dialog.figure-zoom-dialog {
    margin: auto;
    padding: 0;
    background: var(--bg-elevated);
    color: var(--ink-primary);
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-overlay);
    box-shadow: var(--shadow-popover);
    max-width: min(1180px, 94vw);
    max-height: 92vh;
    width: fit-content;
    overflow: hidden;
  }
  dialog.figure-zoom-dialog::backdrop {
    background: var(--bg-overlay);
  }
  .shell {
    display: flex;
    flex-direction: column;
    max-width: min(1180px, 94vw);
    max-height: 92vh;
    min-width: min(360px, 90vw);
  }
  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    height: 44px;
    padding: 0 12px 0 16px;
    border-bottom: 1px solid var(--border-hairline);
    flex: none;
  }
  .title-group {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
  }
  .title {
    font-size: 13px;
    font-weight: 500;
    color: var(--ink-primary);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .dims {
    font-size: 11px;
    color: var(--ink-muted);
    flex: none;
  }
  .actions {
    display: flex;
    align-items: center;
    gap: 6px;
    flex: none;
  }
  .action-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 26px;
    padding: 0 9px;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
    cursor: pointer;
    text-decoration: none;
    transition: border-color 120ms, color 120ms, background-color 120ms;
  }
  .action-btn:hover {
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }
  .action-btn[aria-pressed='true'] {
    border-color: var(--accent-border);
    background: var(--accent-soft);
    color: var(--accent);
  }
  .close-btn {
    display: grid;
    place-items: center;
    width: 28px;
    height: 28px;
    border-radius: var(--radius-control);
    color: var(--ink-muted);
    cursor: pointer;
    transition: background-color 120ms, color 120ms;
  }
  .close-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }
  .stage {
    flex: 1;
    min-height: 0;
    overflow: auto;
    display: grid;
    place-items: center;
    padding: 16px;
    background: var(--bg-canvas);
  }
  .stage.actual {
    place-items: start;
  }
  .stage-frame {
    display: inline-flex;
    padding: 0;
    margin: auto;
    border-radius: var(--radius-card);
    border: 1px solid var(--border-subtle);
    overflow: hidden;
    cursor: zoom-in;
    background: transparent;
  }
  .stage-frame.actual {
    cursor: zoom-out;
  }
  .stage-frame.has-mat {
    background: var(--figure-mat);
    padding: 14px;
  }
  .stage-frame img {
    display: block;
    max-width: min(1100px, calc(94vw - 48px));
    max-height: calc(92vh - 96px);
    width: auto;
    height: auto;
    object-fit: contain;
  }
  .stage-frame.actual img {
    max-width: none;
    max-height: none;
  }
</style>
