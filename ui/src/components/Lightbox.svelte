<script lang="ts">
  import { showDialog } from '../lib/focus';
  import { onMount, untrack } from 'svelte';
  import type { Attachment, Item, MatchContext } from '../lib/types';
  import { highlightPassage } from '../lib/quickFind';
  import { formatBytes, formatDurationPrecise } from '../lib/format';
  import { appendAssetQueryParam, resolveAssetUrl, savePiece } from '../lib/api';
  import { copyPng, copyTextWithFallback } from '../lib/assetActions';
  import { capturePng, regionAttachment, mediaSource, pieceFilename, type Crop, type MediaPiece } from '../lib/pieces';
  import {
    beginNativePointerDrag, forgetGeneratedPng, isTauri, prewarmDragAttachments, setBrowserAttachmentDragData
  } from '../lib/native';
  import { isEditableTarget, isMacPlatform } from '../lib/hotkeys';
  import CropOverlay from './CropOverlay.svelte';
  import Icon from './Icon.svelte';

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
  let start = $state<number | null>(initial?.derived_kind === 'video_clip' ? initial.start_ms : null);
  let end = $state<number | null>(initial?.derived_kind === 'video_clip' ? initial.end_ms : null);
  let frameReady = $state(false);
  let pressedBackdrop = false;
  let disposed = false;
  const src = $derived.by(() => {
    let url = resolveAssetUrl(att.content_url);
    if (corsMode === 'anonymous') url = appendAssetQueryParam(url, 'cors', '1');
    if (retry) url = appendAssetQueryParam(url, 'retry', String(retry));
    return url;
  });
  const hasCrop = $derived(att.kind === 'image' && cropping && !mediaFailed && !adjusting && Boolean(image && crop?.w && crop.h));
  const region = $derived(start !== null && end !== null && start < end ? { start_ms: start, end_ms: end } : null);
  const clip = $derived(region && regionAttachment(att, region));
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
    if (native && clip) prewarmDragAttachments([clip]);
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
    if (cropping) { cropping = false; adjusting = false; }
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
    if (e.defaultPrevented || e.isComposing || document.fullscreenElement) return;
    const key = e.key.toLowerCase();
    if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && key === 'c') {
      if (canCopyCrop(e.target)) {
        e.preventDefault();
        e.stopPropagation();
        void perform('copy');
      }
      return;
    }
    if (e.metaKey || e.ctrlKey || e.altKey || isEditableTarget(e.target) || !dialog.contains(document.activeElement)) return;
    if (key === 'escape') {
      dismiss();
    } else if (att.kind === 'video' && (key === 'i' || key === 'o')) mark(key);
    else if (cropping || e.target instanceof HTMLVideoElement) return;
    else if (key === 'arrowleft' && hasPrev) onPrev();
    else if (key === 'arrowright' && hasNext) onNext();
    else if (key === ' ' && e.target === dialog) onClose();
    else return;
    e.preventDefault();
    e.stopPropagation();
  }

  function mark(key: 'i' | 'o') {
    if (!video || !Number.isFinite(video.duration)) return;
    const duration = Math.min(Math.round(video.duration * 1000), att.duration_ms || Infinity);
    const at = Math.min(duration, Math.round(video.currentTime * 1000));
    if (key === 'i') {
      if (at >= duration) return tell('Set In before the end of the video.');
      start = at;
      if (end !== null && end <= at) end = null;
    } else {
      if (at <= (start ?? 0)) return tell('Set Out after the start of the clip.');
      end = at;
    }
  }

  function restoreVideo() {
    if (video && (initial?.derived_kind === 'video_clip' || initial?.derived_kind === 'video_frame')) {
      video.pause();
      video.currentTime = (initial.derived_kind === 'video_clip' ? initial.start_ms : initial.timestamp_ms) / 1000;
    } else if (video && initialTimestampMs != null) {
      video.currentTime = initialTimestampMs / 1000;
    }
  }

  async function perform(action: 'copy' | 'save' | 'clip') {
    if (busy) return;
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
        if (!video || !frameReady || video.seeking) return tell('Wait for this frame to load.');
        video.pause();
        piece = { ...mediaSource(att), derived_kind: 'video_frame', timestamp_ms: Math.round(video.currentTime * 1000) };
        png = capturePng(video, { x: 0, y: 0, w: video.videoWidth, h: video.videoHeight });
      }
      if (action === 'copy') {
        await copyPng(png);
        tell(att.kind === 'image' ? 'Crop copied' : 'Frame copied');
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
    {/if}
    {#if !att.source_offline && !cropping}{@render drag(att, 'Drag')}{/if}
    <button type="button" title="Info" aria-label="Info" onclick={() => onInspect(att, entry.item)}>
      <Icon name="info" size={15} /><span class="desktop">Info</span>
    </button>
    <button type="button" title="Download original" aria-label="Download original" onclick={() => onDownload(att)}>
      <Icon name="download" size={15} /><span class="desktop">Download</span>
    </button>
    <button type="button" aria-label="Close lightbox" onclick={onClose}><Icon name="x" size={16} /></button>
  </header>

  <div class="body">
    <div class="stage" data-lightbox-backdrop role="presentation"
      onpointerdown={(e) => pressedBackdrop = e.target === e.currentTarget}
      onclick={(e) => { if (pressedBackdrop && e.target === e.currentTarget && !cropping) onClose(); }}>
      {#if hasPrev && !cropping}
        <button class="nav prev" type="button" aria-label="Previous" onclick={onPrev}><Icon name="chevron-left" size={18} /></button>
      {/if}
      {#if mediaFailed}
        <div class="offline" data-lightbox-nas-offline={!storageAvailable}>
          <Icon name="hard-drive" size={18} />
          {#if !storageAvailable}
            <p>This file is on {storageVolumeLabel || 'external storage'}, which is currently unavailable.</p>
            <button type="button" onclick={() => void onReconnectStorage()}>Reconnect</button>
          {:else}<p>This preview is unavailable.</p>{/if}
          <button type="button" onclick={retryLoad}>Try again</button>
        </div>
      {:else if att.kind === 'video'}
        {#key `${corsMode ?? 'nocors'}:${retry}`}
          <!-- svelte-ignore a11y_media_has_caption -->
          <video bind:this={video} crossorigin={corsMode} src={src} poster={resolveAssetUrl(att.thumb_url)}
            controls playsinline autoplay={!initial} onloadedmetadata={restoreVideo}
            onloadeddata={() => frameReady = true} onerror={handleMediaError}></video>
        {/key}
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
      {#if hasNext && !cropping}
        <button class="nav next" type="button" aria-label="Next" onclick={onNext}><Icon name="chevron-right" size={18} /></button>
      {/if}
      {#if notice}<div class="notice" role="status">{notice}</div>{/if}
    </div>

    {#if showText && text}
      <aside>
        <button type="button" onclick={async () => tell(await copyTextWithFallback(text) ? 'Text copied' : 'Copy failed')}>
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
      <button type="button" disabled={!hasCrop || busy} title={isMacPlatform ? 'Copy Crop (⌘C)' : 'Copy Crop (Ctrl+C)'} onclick={() => perform('copy')}>
        <Icon name="copy" size={14} />Copy Crop <kbd>{isMacPlatform ? '⌘C' : 'Ctrl+C'}</kbd>
      </button>
      {@render drag(rendered?.file ?? null, 'Drag Crop')}
      <button class="primary" type="button" disabled={!hasCrop || busy} onclick={() => perform('save')}>Save Crop</button>
    </footer>
  {:else if att.kind === 'video' && !mediaFailed}
    <footer aria-label="Video tools">
      {#if corsMode}
        <button type="button" disabled={!frameReady || busy} onclick={() => perform('copy')}><Icon name="copy" size={14} />Copy Frame</button>
        <button type="button" disabled={!frameReady || busy} onclick={() => perform('save')}><Icon name="bookmark" size={14} />Save Frame</button>
        <span class="divider"></span>
      {/if}
      <button type="button" onclick={() => mark('i')} disabled={!frameReady} title="Set In (I)" aria-label="Set In (I)">
        Set In <kbd>I</kbd>
      </button>
      <button type="button" onclick={() => mark('o')} disabled={!frameReady} title="Set Out (O)" aria-label="Set Out (O)">
        Set Out <kbd>O</kbd>
      </button>
      {#if start !== null || end !== null}
        <span class="meta" data-range>{start === null ? '…' : formatDurationPrecise(start)} – {end === null ? '…' : formatDurationPrecise(end)}</span>
        <button type="button" title="Clear range" aria-label="Clear range" onclick={() => { start = end = null; }}><Icon name="x" size={14} /></button>
      {/if}
      {#if clip}
        {@render drag(clip, 'Drag Clip')}
        <button type="button" class="primary" disabled={busy} onclick={() => perform('clip')}>Save Clip</button>
      {/if}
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
  img, video { max-width: 100%; max-height: 100%; user-select: none; }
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
  .divider { height: 16px; border-left: 1px solid var(--border-strong); margin: 0 6px; }
  kbd { border: 1px solid var(--border-strong); padding: 1px 4px; border-radius: 4px; }
  @media (max-width: 860px) {
    header .drag span, header button span.desktop { display: none; }
  }
  @media (max-width: 680px) {
    header, footer { gap: 2px; padding: 5px; }
    header .desktop, header .drag span, .divider, kbd { display: none; }
    button { min-height: 38px; padding-inline: 7px; }
    .body { flex-direction: column; }
    .stage { padding: 6px; }
    aside { width: 100%; max-height: 42%; }
  }
</style>
