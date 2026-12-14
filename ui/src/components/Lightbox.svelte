<script lang="ts">
  import { showDialog } from '../lib/focus';
  import { dismissLayer } from '../lib/layerStack';
  import { onMount, untrack, type Snippet } from 'svelte';
  import type { Attachment, Item, MatchContext } from '../lib/types';
  import { highlightPassage } from '../lib/quickFind';
  import { formatBytes } from '../lib/format';
  import { appendAssetQueryParam, resolveAssetUrl, savePiece } from '../lib/api';
  import { copyPng, copyTextWithFallback } from '../lib/assetActions';
  import { copyFeedback } from '../lib/copyFeedback';
  import { capturePng, mediaSource, pieceFilename, type Crop, type MediaPiece, type Region } from '../lib/pieces';
  import {
    beginNativePointerDrag, forgetGeneratedPng, isTauri, prewarmDragAttachments, setBrowserAttachmentDragData
  } from '../lib/native';
  import { isEditableTarget, isMacPlatform } from '../lib/hotkeys';
  import CropOverlay from './CropOverlay.svelte';
  import Icon from './Icon.svelte';
  import type VideoPlayer from './VideoPlayer.svelte';

  let {
    entry, channel, hasPrev, hasNext, tauriMac, storageAvailable, storageVolumeLabel,
    initialShowText = false, highlightQuery, initialTimestampMs,
    onReconnectStorage, onClose, onPrev, onNext, onJumpChannel, onDownload, onInspect, onSaved
  }: {
    entry: { att: Attachment; item: Item; piece?: MediaPiece };
    initialShowText?: boolean;
    highlightQuery?: MatchContext;
    initialTimestampMs?: number;
    channel: string;
    hasPrev: boolean;
    hasNext: boolean;
    tauriMac: boolean;
    storageAvailable: boolean;
    storageVolumeLabel: string;
    onReconnectStorage: () => Promise<void> | void;
    onClose: () => void;
    onPrev: () => void;
    onNext: () => void;
    onJumpChannel: (slug: string) => void;
    onDownload: (att: Attachment) => void;
    onInspect: (att: Attachment, item: Item) => void;
    onSaved: (item: Item) => void;
  } = $props();

  const att = $derived(entry.att);
  const native = isTauri();
  const initial = untrack(() => entry.piece);
  let dialog: HTMLDialogElement;
  let mediaFailed = $state(false);
  let corsMode = $state<'anonymous' | undefined>('anonymous');
  let retry = $state(0);
  let busy = $state(false);
  let notice = $state('');
  let timer: ReturnType<typeof setTimeout>;
  let image = $state<HTMLImageElement>();
  let video = $state<HTMLVideoElement>();
  let width = $state(0);
  let height = $state(0);
  let displayWidth = $state(0);
  let displayHeight = $state(0);
  let showText = $state(untrack(() => initialShowText));
  let recognized = $state<HTMLElement>();
  $effect(() => {
    if (recognized && showText && highlightQuery) return highlightPassage(recognized, highlightQuery, recognized, 'search-match');
  });
  let cropping = $state(initial?.derived_kind === 'image_crop');
  let adjusting = $state(false);
  let crop = $state<Crop | null>(initial?.derived_kind === 'image_crop' ? initial.crop : null);
  let rendered = $state.raw<{ file: Attachment; blob: Blob; piece: MediaPiece } | null>(null);
  let player = $state<ReturnType<typeof VideoPlayer>>();
  let trimming = $state(initial?.derived_kind === 'video_clip');
  let pressedBackdrop = false;
  let disposed = false;
  const src = $derived.by(() => {
    let url = resolveAssetUrl(att.content_url);
    if (corsMode === 'anonymous') url = appendAssetQueryParam(url, 'cors', '1');
    if (retry) url = appendAssetQueryParam(url, 'retry', String(retry));
    return url;
  });
  const hasCrop = $derived(att.kind === 'image' && cropping && !mediaFailed && !adjusting && Boolean(image && crop?.w && crop.h));
  const text = $derived(att.extracted_text?.trim() ? att.extracted_text : '');

  onMount(() => {
    if (native && !att.source_offline) prewarmDragAttachments([att], { eager: true });
    window.addEventListener('keydown', keydown, true);
    window.addEventListener('copy', onCopy, true);
    return () => {
      disposed = true;
      clearTimeout(timer);
      window.removeEventListener('keydown', keydown, true);
      window.removeEventListener('copy', onCopy, true);
    };
  });

  function tell(message: string) {
    if (disposed) return;
    notice = message;
    clearTimeout(timer);
    timer = setTimeout(() => notice = '', 3200);
  }

  function retryLoad() {
    mediaFailed = false;
    corsMode = 'anonymous';
    retry += 1;
  }

  function handleMediaError() {
    video = undefined;
    if (corsMode === 'anonymous' && storageAvailable && !att.source_offline) {
      corsMode = undefined;
      cropping = false;
      adjusting = false;
      return;
    }
    mediaFailed = true;
  }

  $effect(() => {
    const available = storageAvailable;
    if (available && untrack(() => mediaFailed)) retryLoad();
  });

  $effect(() => {
    rendered = null;
    if (!image || !cropping || !crop?.w || !crop.h || adjusting || !width || !height || mediaFailed) return;
    const piece: MediaPiece = { ...mediaSource(att), derived_kind: 'image_crop', crop: { ...crop } };
    let cancelled = false;
    let file: Attachment | undefined;
    const source = att;
    void capturePng(image, piece.crop).then((blob) => {
      if (cancelled) return;
      file = { ...source, content_url: URL.createObjectURL(blob), thumb_url: undefined, mime_type: 'image/png',
        filename: pieceFilename(source, piece), width: piece.crop.w, height: piece.crop.h, size_bytes: blob.size };
      rendered = { blob, file, piece };
    }).catch(() => { if (!cancelled) tell('Could not render this crop.'); });
    return () => {
      cancelled = true;
      if (file) {
        forgetGeneratedPng(file);
        URL.revokeObjectURL(file.content_url);
      }
    };
  });

  function dismiss() {
    if (player && document.fullscreenElement) return void player.toggleFullscreen();
    if (cropping) { cropping = false; adjusting = false; }
    else if (trimming) trimming = false;
    else if (showText) showText = false;
    else return onClose();
    dialog.focus({ preventScroll: true });
  }

  function canCopyCrop(target: EventTarget | null): boolean {
    if (!hasCrop || document.fullscreenElement || isEditableTarget(target)) return false;
    if (window.getSelection()?.toString()) return false;
    const active = document.activeElement;
    return !active || active === document.body || dialog.contains(active);
  }

  function onCopy(e: ClipboardEvent) {
    if (e.defaultPrevented || !canCopyCrop(e.target)) return;
    e.preventDefault();
    e.stopPropagation();
    if (!busy) void perform('copy');
  }

  function keydown(e: KeyboardEvent) {
    if (e.defaultPrevented || e.isComposing || (document.fullscreenElement && !player)) return;
    const key = e.key.toLowerCase();
    if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && key === 'c') {
      if (canCopyCrop(e.target)) {
        e.preventDefault();
        e.stopPropagation();
        void perform('copy');
      }
      return;
    }
    const volume = player && e.target instanceof HTMLInputElement && e.target.type === 'range';
    if (e.metaKey || e.ctrlKey || e.altKey || (!volume && isEditableTarget(e.target)) || !dialog.contains(document.activeElement)) return;
    if (dismissLayer(e, [dismiss])) return;
    if (!player?.handleKey(e)) {
      if (cropping || trimming || volume || document.fullscreenElement) return;
      if (key === 'arrowleft' && hasPrev) onPrev();
      else if (key === 'arrowright' && hasNext) onNext();
      else if (key === ' ' && e.target === dialog && att.kind === 'image') onClose();
      else return;
    }
    e.preventDefault();
    e.stopPropagation();
  }

  async function perform(action: 'copy' | 'save' | 'clip', region?: Region, event?: MouseEvent) {
    if (busy) return;
    const copied = action === 'copy' && copyFeedback(event ?? dialog.querySelector('[data-copy-crop]'));
    busy = true;
    try {
      if (action === 'clip') {
        if (!region) return;
        const saved = await savePiece(channel, { ...mediaSource(att), derived_kind: 'video_clip', ...region });
        onSaved(saved);
        tell(`Clip saved in #${saved.channel_slug}`);
        return;
      }
      let piece: MediaPiece;
      let png: Promise<Blob>;
      if (att.kind === 'image') {
        if (!image || !crop?.w || !crop.h) return;
        const rect = { ...crop };
        piece = rendered?.piece ?? { ...mediaSource(att), derived_kind: 'image_crop', crop: rect };
        png = rendered ? Promise.resolve(rendered.blob) : capturePng(image, rect);
      } else {
        if (!video || video.seeking) return tell('Wait for this frame to load.');
        video.pause();
        piece = { ...mediaSource(att), derived_kind: 'video_frame', timestamp_ms: Math.round(video.currentTime * 1000) };
        png = capturePng(video, { x: 0, y: 0, w: video.videoWidth, h: video.videoHeight });
      }
      if (action === 'copy') {
        await copyPng(png);
        if (copied) copied();
      } else {
        const saved = await savePiece(channel, piece, { file: await png, name: pieceFilename(att, piece) });
        onSaved(saved);
        tell(`Saved in #${saved.channel_slug}`);
      }
    } catch (err) {
      tell(err instanceof Error ? err.message : String(err));
    } finally {
      busy = false;
    }
  }
</script>

{#snippet drag(file: Attachment | null, label: string)}
  <button type="button" class="drag" disabled={!file} draggable={!native && !!file}
    onpointerenter={() => native && file && prewarmDragAttachments([file])}
    onpointerdown={(e) => file && beginNativePointerDrag(e, () => [file], { onError: tell })}
    ondragstart={(e) => !native && file && setBrowserAttachmentDragData(e, file)}
    title={label + ' to another app'} aria-label={label}>
    <Icon name="grip" size={14} /><span>{label}</span>
  </button>
{/snippet}

{#snippet stage(content: Snippet)}
  <div class="stage" class:movie={att.kind === 'video'} data-lightbox-backdrop role="presentation"
    onpointerdown={(e) => pressedBackdrop = e.isPrimary && e.target === e.currentTarget}
    onclick={(e) => {
      if (pressedBackdrop && e.target === e.currentTarget && !cropping && !document.fullscreenElement) onClose();
    }}>
    {#if hasPrev && !cropping && !trimming}
      <button class="nav prev" type="button" aria-label="Previous" onclick={onPrev}><Icon name="chevron-left" size={18} /></button>
    {/if}
    {@render content()}
    {#if hasNext && !cropping && !trimming}
      <button class="nav next" type="button" aria-label="Next" onclick={onNext}><Icon name="chevron-right" size={18} /></button>
    {/if}
    {#if notice}<div class="notice" role="status">{notice}</div>{/if}
  </div>
{/snippet}

<dialog bind:this={dialog} use:showDialog aria-label={att.filename} data-wzyrm-part="lightbox" oncancel={(e) => { e.preventDefault(); dismiss(); }}>
  <header class:mac={tauriMac} data-tauri-drag-region>
    <strong title={att.filename} data-tauri-drag-region>{att.filename}</strong>
    <span class="meta desktop">{formatBytes(att.size_bytes)}</span>
    {#if entry.item.channel_slug}
      <button type="button" class="desktop channel" title={`#${entry.item.channel_slug}`} onclick={() => { onJumpChannel(entry.item.channel_slug!); onClose(); }}>#{entry.item.channel_slug}</button>
    {/if}
    <div class="spacer" data-tauri-drag-region></div>
    {#if att.kind === 'image' && !mediaFailed}
      {#if text}
        <button type="button" aria-pressed={showText} onclick={() => { showText = !showText; cropping = false; }}>
          <Icon name="file-text" size={14} />Text
        </button>
      {/if}
      {#if corsMode}
        <button type="button" aria-pressed={cropping} onclick={() => { cropping = !cropping; showText = false; }}>
          <Icon name="crop" size={14} />Crop
        </button>
      {/if}
    {:else if att.kind === 'video' && !mediaFailed}
      {#if corsMode}
        <button type="button" aria-label="Copy Frame" data-tip disabled={!video || busy} onclick={e => perform('copy', undefined, e)}>
          <Icon name="copy" size={14} /><span class="frame-label">Copy Frame</span>
        </button>
        <button type="button" aria-label="Save Frame" title="Save Frame" disabled={!video || busy} onclick={() => perform('save')}>
          <Icon name="bookmark" size={14} /><span class="frame-label">Save Frame</span>
        </button>
      {/if}
      <button type="button" aria-pressed={trimming} title="Trim video (I / O)" onclick={() => trimming = !trimming}>
        <Icon name="scissors" size={14} />Trim
      </button>
    {/if}
    {#if !att.source_offline && !cropping}{@render drag(att, 'Drag')}{/if}
    <button type="button" title="Info" aria-label="Info" onclick={() => onInspect(att, entry.item)}>
      <Icon name="info" size={15} /><span class="desktop">Info</span>
    </button>
    <button type="button" title="Download original" aria-label="Download original" onclick={() => onDownload(att)}>
      <Icon name="download" size={15} /><span class="desktop">Download</span>
    </button>
    <button type="button" aria-label="Close lightbox" data-shortcut="Esc" onclick={onClose}><Icon name="x" size={16} /></button>
  </header>

  <div class="body">
    {#snippet still()}
      {#if mediaFailed}
        <div class="offline" data-lightbox-nas-offline={!storageAvailable}>
          <Icon name="hard-drive" size={18} />
          {#if !storageAvailable}
            <p>This file is on {storageVolumeLabel || 'external storage'}, which is currently unavailable.</p>
            <button type="button" onclick={() => void onReconnectStorage()}>Reconnect</button>
          {:else}<p>This preview is unavailable.</p>{/if}
          <button type="button" onclick={retryLoad}>Try again</button>
        </div>
      {:else}
        {#key `${corsMode ?? 'nocors'}:${retry}`}
          <img bind:this={image} bind:clientWidth={displayWidth} bind:clientHeight={displayHeight}
            crossorigin={corsMode} src={src} alt={att.filename} draggable="false"
            onload={() => { if (image) { width = image.naturalWidth; height = image.naturalHeight; } }}
            onerror={handleMediaError} />
        {/key}
        {#if cropping && width && height}
          <div class="overlay" style:width={displayWidth + 'px'} style:height={displayHeight + 'px'}>
            <CropOverlay {width} {height} bind:rect={crop} bind:adjusting />
          </div>
        {/if}
      {/if}
    {/snippet}

    {#if att.kind === 'video' && !mediaFailed}
      {#await import('./VideoPlayer.svelte') then { default: Player }}
        {#key `${corsMode ?? 'nocors'}:${retry}`}
          <Player bind:this={player} bind:trimming {att} {initial} {initialTimestampMs} {src} {corsMode} {stage}
            onReady={(node) => video = node} onError={handleMediaError} onNotice={tell}>
            {#snippet clipActions(clip: Attachment | null, region: Region)}
              {@render drag(clip, 'Drag Clip')}
              <button type="button" class="primary" disabled={!clip || busy} onclick={() => perform('clip', region)}>Save Clip</button>
            {/snippet}
          </Player>
        {/key}
      {:catch}
        <div class="offline" role="alert">Could not load the video player. Reload the app to try again.</div>
      {/await}
    {:else}
      {@render stage(still)}
    {/if}

    {#if showText && text}
      <aside>
        <button type="button" onclick={async e => {
          const done = copyFeedback(e);
          if (await copyTextWithFallback(text)) done();
          else tell('Copy failed');
        }}>
          <Icon name="copy" size={14} />Copy recognized text
        </button>
        <div class="recognized" bind:this={recognized}>{text}</div>
      </aside>
    {/if}
  </div>
  {#if cropping && !mediaFailed}
    <footer aria-label="Crop tools">
      <span class="meta">{crop?.w && crop.h ? `${crop.w} × ${crop.h}` : 'Drag to select a crop'}</span>
      <button type="button" disabled={!crop} onclick={() => crop = null}>Reset</button>
      <button type="button" data-copy-crop disabled={!hasCrop || busy} data-tip="Copy Crop"
        data-shortcut={isMacPlatform ? '⌘C' : 'Ctrl+C'} onclick={e => perform('copy', undefined, e)}>
        <Icon name="copy" size={14} />Copy Crop <kbd>{isMacPlatform ? '⌘C' : 'Ctrl+C'}</kbd>
      </button>
      {@render drag(rendered?.file ?? null, 'Drag Crop')}
      <button class="primary" type="button" disabled={!hasCrop || busy} onclick={() => perform('save')}>Save Crop</button>
    </footer>
  {/if}
</dialog>

<style>
  dialog[open] { display: flex; flex-direction: column; margin: 0; width: 100vw; max-width: none; height: 100dvh; max-height: none; background: var(--bg-media); color: var(--ink-primary); font-size: 12px; }
  header, footer, button { display: flex; align-items: center; gap: 5px; }
  header, footer { background: var(--bg-elevated); flex: none; padding: 7px 12px; min-height: 44px; user-select: none; }
  header.mac { height: var(--titlebar-height); min-height: 0; padding-block: 0; padding-left: var(--traffic-light-inset); }
  .channel { display: block; max-width: 20vw; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  strong { font-weight: 500; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .meta, kbd { font: 11px var(--font-mono); font-variant-numeric: tabular-nums; color: var(--ink-secondary); white-space: nowrap; }
  .meta { padding-inline: 6px; }
  .spacer { flex: 1; height: 28px; }
  button { flex: none; cursor: pointer; min-height: 30px; padding: 0 9px; color: var(--ink-secondary); border-radius: var(--radius-control); }
  button:hover, button[aria-pressed="true"] { background: var(--bg-selected); color: var(--ink-primary); }
  button:focus-visible { outline: 2px solid var(--accent); }
  .primary { background: var(--action-primary-bg); color: var(--action-primary-ink); }
  .primary:hover { background: var(--action-primary-hover); color: var(--action-primary-ink); }
  button:disabled { opacity: .55; cursor: default; }
  .drag:enabled { cursor: grab; touch-action: none; }
  .drag:active { cursor: grabbing; }
  .body, .stage { flex: 1; min-height: 0; min-width: 0; display: flex; }
  .stage { align-items: center; justify-content: center; position: relative; padding: 16px; }
  .movie { container-type: size; }
  :global(:fullscreen) .movie .nav { display: none; }
  img { max-width: 100%; max-height: 100%; user-select: none; }
  .overlay { position: absolute; }
  .nav, .offline, .notice { color: var(--ink-primary); background: var(--bg-elevated); }
  .nav { position: absolute; z-index: 1; width: 32px; height: 32px; justify-content: center; border-radius: 50%; padding: 0; }
  .prev { left: 12px; }
  .next { right: 12px; }
  .notice { position: absolute; top: 14px; max-width: 95%; padding: 7px 12px; border-radius: var(--radius-card); box-shadow: var(--shadow-toolbar); pointer-events: none; }
  .offline { padding: 20px; border-radius: var(--radius-overlay); max-width: 360px; text-align: center; }
  .offline button { display: inline-flex; border: 1px solid var(--border-subtle); margin-top: 10px; }
  aside { background: var(--bg-canvas); width: min(340px, 38vw); padding: 12px; display: flex; flex-direction: column; }
  .recognized { margin-top: 8px; user-select: text; white-space: pre-wrap; overflow: auto; overflow-wrap: anywhere; padding: 4px 8px; font-size: 13px; line-height: 1.6; }
  footer { justify-content: center; flex-wrap: wrap; }
  kbd { border: 1px solid var(--border-strong); padding: 1px 4px; border-radius: 4px; }
  @media (max-width: 860px) {
    header .drag span, header button span.desktop { display: none; }
  }
  @media (max-width: 960px) {
    .frame-label { display: none; }
  }
  @media (max-width: 680px) {
    header, footer { gap: 2px; padding: 5px; }
    header .desktop, header .drag span, kbd { display: none; }
    button { min-height: 38px; padding-inline: 7px; }
    .body { flex-direction: column; }
    .stage { padding: 6px; }
    aside { width: 100%; max-height: 42%; }
  }
</style>
