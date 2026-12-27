<script lang="ts">
  import { restoreDialogFocus, showDialog } from '../lib/focus';
  import { dismissLayer } from '../lib/layerStack';
  import { onMount, tick, untrack, type Snippet } from 'svelte';
  import { horizontalSwipe, swipeCommits } from '../lib/swipe';
  import type { Attachment, Item, MatchContext } from '../lib/types';
  import { highlightPassage } from '../lib/quickFind';
  import { formatBytes } from '../lib/format';
  import { savePiece } from '../lib/api';
  import { createClipSaver } from '../lib/capture';
  import type { SavedLink } from '../lib/saveFeedback';
  import SaveNotice from './SaveNotice.svelte';
  import { copyAttachments, copyPng, copyTextWithFallback } from '../lib/assetActions';
  import { copyFeedback } from '../lib/copyFeedback';
  import { capturePng, mediaSource, pieceFilename, type Crop, type MediaPiece, type Region } from '../lib/pieces';
  import {
    beginNativePointerDrag, forgetGeneratedFile, isTauri, prewarmDragAttachments, setBrowserAttachmentDragData
  } from '../lib/native';
  import { isCompositionKey, formatComboDisplay, isEditing, isMacPlatform, matchesHotkey } from '../lib/hotkeys';
  import { isUndoShortcut } from '../lib/undo';
  import { maxScale, transformFor, type View } from '../lib/lightboxZoom';
  import { pauseActiveMedia } from '../lib/mediaPlayback';
  import CropOverlay from './CropOverlay.svelte';
  import { isPDF } from '../lib/filesView';
  import DocumentPreview from './DocumentPreview.svelte';
  import FileTypeIcon from './FileTypeIcon.svelte';
  import Icon from './Icon.svelte';
  import { useMediaTools } from '../lib/mediaTools.svelte';
  import LightboxCompare, { type Backdrop } from './LightboxCompare.svelte';
  import { isSvgImage } from '../lib/imagePreview';
  import ImagePreviewStatus from './ImagePreviewStatus.svelte';
  import { PreviewMedia } from '../lib/previewMedia.svelte';
  import LightboxFilmstrip from './LightboxFilmstrip.svelte';
  import type VideoPlayer from './VideoPlayer.svelte';

  type Entry = { att: Attachment; item: Item };
  let {
    entry, items, selectedIds, selectedAttachments, channel, tauriMac, storageAvailable, storageVolumeLabel,
    initialShowText = false, highlightQuery, initialTimestampMs, shelfCombo,
    onReconnectStorage, onClose, onNavigate, onToggle, onShelf, onJumpChannel, onDownload, onInspect, onSaved
  }: {
    entry: Entry & { piece?: MediaPiece; peek?: boolean; compareId?: string | null };
    items: Entry[];
    selectedIds: Set<string>;
    selectedAttachments: Attachment[];
    initialShowText?: boolean;
    highlightQuery?: MatchContext;
    initialTimestampMs?: number;
    shelfCombo: string;
    channel?: string;
    tauriMac: boolean;
    storageAvailable: boolean;
    storageVolumeLabel: string;
    onReconnectStorage: () => Promise<void> | void;
    onClose: () => void;
    onNavigate: (entry: Entry) => void;
    onShelf: (item: Item, file: Attachment, notify: (message: string) => void) => Promise<void>;
    onToggle: (att: Attachment) => void;
    onJumpChannel: (slug: string) => void;
    onDownload: (att: Attachment) => void;
    onInspect: (att: Attachment, item: Item) => void;
    onSaved: (item: Item) => SavedLink;
  } = $props();

  const att = $derived(entry.att);
  const native = isTauri();
  const tools = useMediaTools();
  const initial = $derived(entry.piece);
  const isImage = $derived(att.kind === 'image');
  const primary = $derived(new PreviewMedia(att));
  const image = $derived(primary.image);
  const index = $derived(items.findIndex(file => file.att.id === att.id));
  const multiple = $derived(index >= 0 && items.length > 1);
  const alternatives = $derived(items.filter(file => file.att.kind === 'image' && file.att.id !== att.id));
  const text = $derived(att.extracted_text?.trim() ? att.extracted_text : '');
  const backdrops = { dark: 'Dark', light: 'Light', checkerboard: 'Checkerboard', gray: 'Mid Gray' } as const;

  let dialog: HTMLDialogElement;
  let noticeEl = $state<HTMLElement>();
  let restoreAfterNotice: HTMLElement | null = null;
  let pending = $state<'copy' | 'save' | 'clip' | 'undo'>();
  const busy = $derived(!!pending);
  let notice = $state<string | SavedLink>('');
  let swatch = $state('');
  let copied = $state(false);
  let timer: ReturnType<typeof setTimeout>;
  let copyTimer: ReturnType<typeof setTimeout>;
  let video = $state<HTMLVideoElement>();
  let showText = $state(untrack(() => initialShowText));
  let recognized = $state<HTMLElement>();
  let cropping = $state(untrack(() => initial?.derived_kind === 'image_crop'));
  let adjusting = $state(false);
  let crop = $state<Crop | null>(untrack(() => initial?.derived_kind === 'image_crop' ? initial.crop : null));
  let rendered = $state.raw<{ file: Attachment; blob: Blob; piece: MediaPiece } | null>(null);
  let player = $state<ReturnType<typeof VideoPlayer>>();
  const saveClip = createClipSaver(() => {
    tools.reportMissing();
    player?.showMediaTools();
  });
  let trimming = $state(untrack(() => initial?.derived_kind === 'video_clip'));
  let pressedBackdrop = false;
  let slideMotion: Animation | undefined;
  let disposed = false;
  let viewer = $state<ReturnType<typeof LightboxCompare>>();
  let view = $state.raw<View>(null);
  let stripOpen = $state(true);
  let chosenBackdrop = $state(storedBackdrop());
  let eyedropper = $state(false);
  let option = $state(false);
  let flickKey = $state(false);
  let flickButton = $state(false);
  let compareId = $state(untrack(() => entry.compareId !== undefined ? entry.compareId : (
    isImage && !entry.peek && !initial && !initialShowText && selectedIds.has(att.id)
      ? alternatives.find(file => selectedIds.has(file.att.id))?.att.id : undefined
  )));
  const reference = $derived(compareId ? alternatives.find(file => file.att.id === compareId) : undefined);
  const backdrop = $derived(chosenBackdrop ?? (isSvgImage(att) || isSvgImage(reference?.att) ? 'light' : 'dark'));
  const secondary = $derived(reference && new PreviewMedia(reference.att));
  const flick = $derived(!!secondary?.image && (flickKey || flickButton));
  const picking = $derived(isImage && !!primary.corsMode && !cropping && (eyedropper || option));
  const hasCrop = $derived(cropping && primary.original && !adjusting && !!(crop?.w && crop.h));
  const frame = $derived(primary.frame(secondary));
  const scale = $derived(transformFor(frame, view).scale);
  const browsing = $derived(!cropping && !trimming);
  const sequence = $derived(secondary ? alternatives : items);
  const position = $derived(secondary ? sequence.findIndex(item => item.att.id === compareId) : index);

  function storedBackdrop(): Backdrop | undefined {
    try {
      const value = localStorage.getItem('wzyrm_lightbox_backdrop');
      if (value && Object.hasOwn(backdrops, value)) return value as Backdrop;
    } catch {}
  }

  function setBackdrop(value: Backdrop) {
    chosenBackdrop = value;
    try { localStorage.setItem('wzyrm_lightbox_backdrop', value); } catch {}
  }

  $effect(() => {
    if (att.kind === 'video' && att.id) {
      pauseActiveMedia(untrack(() => video));
    }
  });

  onMount(() => {
    window.addEventListener('keydown', keydown, true);
    window.addEventListener('copy', onCopy, true);
    return () => {
      disposed = true;
      slideMotion?.cancel();
      clearTimeout(timer);
      clearTimeout(copyTimer);
      window.removeEventListener('keydown', keydown, true);
      window.removeEventListener('copy', onCopy, true);
    };
  });

  $effect(() => {
    if (native && !att.source_offline) prewarmDragAttachments([att], { eager: true });
  });

  $effect(() => {
    if (recognized && showText && highlightQuery) return highlightPassage(recognized, highlightQuery, recognized, 'search-match');
  });

  function clearNotice() {
    const insideNotice = !!noticeEl && noticeEl.contains(document.activeElement);
    if (insideNotice && dialog?.open) {
      restoreDialogFocus(dialog, [restoreAfterNotice, dialog.querySelector<HTMLElement>('.close')]);
    }
    notice = '';
    restoreAfterNotice = null;
  }

  function tell(message: string | SavedLink, color = '') {
    if (disposed) return;
    notice = message;
    swatch = color;
    clearTimeout(timer);
    timer = setTimeout(clearNotice, color ? 1600 : typeof message === 'string' ? 3200 : 7000);
  }

  async function pickColor(hex: string) {
    if (await copyTextWithFallback(hex)) tell(`${hex} copied`, hex);
    else tell('Could not copy this color.');
  }

  function confirmCopy() {
    if (disposed) return;
    copied = true;
    clearTimeout(copyTimer);
    copyTimer = setTimeout(() => copied = false, 1500);
  }

  function handleVideoError() {
    video = undefined;
    primary.videoError(storageAvailable);
  }

  $effect(() => {
    if (storageAvailable) untrack(() => {
      if (primary.failed || primary.issue) primary.reload();
      if (secondary?.failed || secondary?.issue) secondary.reload();
    });
  });

  $effect(() => {
    rendered = null;
    copied = false;
    if (!image || !hasCrop || !crop) return;
    const piece: MediaPiece = { ...mediaSource(att), derived_kind: 'image_crop', crop: { ...crop } };
    let cancelled = false;
    let file: Attachment | undefined;
    const source = att;
    void capturePng(image, piece.crop).then((blob) => {
      if (cancelled) return;
      file = {
        id: source.id,
        item_id: source.item_id,
        kind: 'image',
        storage_mode: 'managed',
        storage_backend: 'local',
        content_url: URL.createObjectURL(blob),
        mime_type: 'image/png',
        filename: `crop_${piece.crop.w}x${piece.crop.h}.png`,
        width: piece.crop.w,
        height: piece.crop.h,
        size_bytes: blob.size,
        created_at: source.created_at
      };
      rendered = { blob, file, piece };
    }).catch(() => { if (!cancelled) tell('Could not render this crop.'); });
    return () => {
      cancelled = true;
      if (file) {
        forgetGeneratedFile(file);
        URL.revokeObjectURL(file.content_url);
      }
    };
  });

  export function comparisonId() {
    // A restored single image must stay single even when two files are selected.
    return reference?.att.id ?? null;
  }

  function compare(next?: Entry) {
    flickKey = flickButton = false;
    compareId = next?.att.id;
    if (next) {
      showText = cropping = adjusting = false;
      stripOpen = true;
    }
  }

  function toggleCompare() {
    if (secondary) compare();
    else compare(alternatives.find(file => selectedIds.has(file.att.id)) ??
      items.slice(index + 1).find(file => file.att.kind === 'image') ?? alternatives[0]);
  }

  function navigate(next: Entry, swap = false) {
    compare(swap ? entry : undefined);
    if (!swap) view = null;
    showText = cropping = adjusting = trimming = copied = false;
    crop = null;
    video = undefined;
    clearNotice();
    if (next.att.kind !== 'image') eyedropper = option = false;
    onNavigate(next);
  }

  function choose(next: Entry, asReference: boolean) {
    if (att.id === next.att.id) return;
    if (isImage && next.att.kind === 'image' && (secondary || asReference)) compare(next);
    else navigate(next);
  }

  function step(delta: number) {
    const next = sequence[position + delta];
    if (!next || position < 0) return;
    const fromNav = document.activeElement instanceof HTMLElement && document.activeElement.classList.contains('nav')
      ? document.activeElement : null;
    choose(next, false);
    if (fromNav) {
      void tick().then(() => {
        if (!disposed && dialog?.open && (!document.activeElement || !dialog.contains(document.activeElement))) {
          restoreDialogFocus(dialog, [fromNav, dialog.querySelector<HTMLElement>('.nav')]);
        }
      });
    }
  }

  function swipeStage(stage: HTMLElement) {
    const canSwipe = () => multiple && browsing && !view && !picking && !entry.peek && !secondary &&
      !busy && !document.fullscreenElement && (isImage || att.kind === 'video');
    return horizontalSwipe(stage, target => {
      if (!canSwipe() || target.closest('button:not([data-lightbox-slide]), a, input, [role="slider"], audio, video[controls]')) return;
      const slide = stage.querySelector<HTMLElement>('[data-lightbox-slide]');
      if (!slide) return;
      const id = att.id;
      const width = stage.clientWidth;
      let offset = 0;
      return {
        accepts: () => canSwipe() && att.id === id,
        move(dx) {
          slideMotion?.cancel();
          const direction = -Math.sign(dx);
          offset = sequence[position + direction] ? dx : Math.sign(dx) * Math.min(36, Math.abs(dx) * 0.18);
          slide.style.transform = `translate3d(${offset}px, 0, 0)`;
        },
        async finish(dx, velocity) {
          slide.style.removeProperty('transform');
          if (disposed || !slide.isConnected || id !== att.id || !canSwipe()) return;
          const direction = -Math.sign(dx);
          const next = sequence[position + direction];
          if (next && swipeCommits(dx, velocity, Math.min(width * 0.22, 110))) {
            step(direction);
            offset = direction * Math.min(width * 0.25, 88);
            await tick();
            if (disposed || att.id !== next.att.id) return;
          }
          if (matchMedia('(prefers-reduced-motion: reduce)').matches) return;
          slideMotion = dialog.querySelector('[data-lightbox-slide]')?.animate(
            [{ transform: `translate3d(${offset}px, 0, 0)` }, { transform: 'translate3d(0, 0, 0)' }],
            { duration: 140, easing: 'cubic-bezier(.2,.8,.2,1)' });
        }
      };
    });
  }

  function toggleCrop() {
    compare();
    eyedropper = option = showText = adjusting = copied = false;
    cropping = !cropping;
    if (!cropping) dialog.focus({ preventScroll: true });
  }

  function dismiss() {
    if (entry.peek) return onClose();
    if (player && document.fullscreenElement) return void player.toggleFullscreen();
    if (picking) eyedropper = option = false;
    else if (cropping) toggleCrop();
    else if (trimming) trimming = false;
    else if (showText) showText = false;
    else if (secondary) compare();
    else return onClose();
    dialog.focus({ preventScroll: true });
  }

  function ownsFocus() {
    // A button disabled during copy or removed during navigation can leave focus on body.
    const active = document.activeElement;
    return dialog.open && (!active || active === document.body || dialog.contains(active));
  }

  function canCopyImage(event: Event): boolean {
    return !!image && (!cropping || hasCrop) && !document.fullscreenElement &&
      !isEditing(event) && !window.getSelection()?.toString() && ownsFocus();
  }

  function onCopy(e: ClipboardEvent) {
    if (e.defaultPrevented || !canCopyImage(e)) return;
    e.preventDefault();
    e.stopPropagation();
    if (!busy) void perform('copy');
  }

  function keydown(e: KeyboardEvent) {
    if (e.defaultPrevented || isCompositionKey(e) || (document.fullscreenElement && !player)) return;
    const key = e.key.toLowerCase();
    if (typeof notice !== 'string' && notice.undo && ownsFocus() && isUndoShortcut(e, isEditing(e))) {
      e.preventDefault();
      e.stopPropagation();
      void undoClip();
      return;
    }
    if (key === ' ' && e.target instanceof Element &&
        (e.target.closest('[data-wzyrm-part="media-tools"]') || (player && e.target instanceof HTMLButtonElement))) return;
    if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && key === 'c') {
      if (canCopyImage(e)) {
        e.preventDefault();
        e.stopPropagation();
        if (!e.repeat) void perform('copy');
      }
      return;
    }
    if (browsing && ownsFocus() && matchesHotkey(e, shelfCombo)) {
      e.preventDefault();
      e.stopPropagation();
      if (!e.repeat) void onShelf(entry.item, att, tell);
      return;
    }
    const volume = player && e.target instanceof HTMLInputElement && e.target.type === 'range';
    if (e.metaKey || e.ctrlKey || (!volume && isEditing(e)) || !ownsFocus()) return;
    if (dismissLayer(e, [dismiss])) return;
    if (key === ' ' && entry.peek) {
      e.preventDefault();
    } else if (key === 'alt' && image && primary.corsMode && !cropping && !viewer?.isDragging()) {
      if (!e.repeat) option = true;
    } else if (e.altKey) return;
    else if (!player?.handleKey(e)) {
      if (volume || document.fullscreenElement) return;
      if (image && (key === '+' || key === '=')) viewer?.zoom('in');
      else if (image && key === '-') viewer?.zoom('out');
      else if (image && key === '0') viewer?.zoom('fit');
      else if (isImage && key === '1') viewer?.zoom('actual');
      else if (image && primary.corsMode && key === 'c') { if (!e.repeat) toggleCrop(); }
      else if (!browsing) return;
      else if (key === 'arrowleft') step(-1);
      else if (key === 'arrowright') step(1);
      else if (key === ' ' && (e.target === dialog || e.target === document.body) && !player) { if (!e.repeat) onClose(); }
      else if (key === 'x') { if (!e.repeat) onToggle(att); }
      else if (key === 'f' && multiple) { if (!e.repeat) stripOpen = !stripOpen; }
      else if (image && primary.corsMode && key === 'e') { if (!e.repeat) eyedropper = !eyedropper; }
      else if (reference && key === 's') { if (!e.repeat) navigate(reference, true); }
      else if (reference && key === '\\') flickKey = true;
      else return;
    }
    e.preventDefault();
    e.stopPropagation();
  }

  function keyup(e: KeyboardEvent) {
    if (e.key === 'Alt') option = false;
    if (e.key === '\\' || e.code === 'Backslash') flickKey = false;
  }

  function finishActionFocus(
    preferred: Array<HTMLElement | null | undefined>,
    parked: boolean
  ) {
    if (disposed || !dialog?.open) return;
    const active = document.activeElement;
    // Preserve focus if the user deliberately tabbed to another control inside the dialog while busy.
    if (active && active !== document.body && dialog.contains(active) && !(parked && active === dialog)) return;
    restoreDialogFocus(dialog, [...preferred, dialog.querySelector<HTMLElement>('.close')]);
  }

  async function undoClip(event?: MouseEvent) {
    if (busy || typeof notice === 'string' || !notice.undo) return;
    const control = event?.currentTarget instanceof HTMLElement ? event.currentTarget : null;
    const trigger = control ?? (document.activeElement instanceof HTMLElement && dialog?.contains(document.activeElement)
      ? document.activeElement : null);
    const parked = !!trigger && trigger !== dialog && document.activeElement === trigger &&
      (trigger === control || !!noticeEl?.contains(trigger));
    const fallback = restoreAfterNotice;
    pending = 'undo';
    if (parked) dialog?.focus({ preventScroll: true });
    try {
      if (await notice.undo()) tell('Clip moved to Recently Deleted');
      else tell('This save can no longer be undone.');
    } catch {
      tell('Could not undo the save. Check your connection and try again.');
    } finally {
      pending = undefined;
      await tick();
      finishActionFocus([fallback, trigger], parked);
    }
  }

  async function perform(action: 'copy' | 'save' | 'clip', region?: Region, event?: MouseEvent) {
    if (busy) return;
    if (action === 'clip' && tools.missing) return player?.showMediaTools();
    const control = event?.currentTarget instanceof HTMLElement ? event.currentTarget : null;
    const trigger = control ?? (document.activeElement instanceof HTMLElement && dialog?.contains(document.activeElement)
      ? document.activeElement : null);
    const parked = !!trigger && trigger !== dialog && document.activeElement === trigger &&
      (trigger === control || trigger instanceof HTMLButtonElement && !trigger.classList.contains('bounds'));
    const copied = action === 'copy' && !isImage && copyFeedback(event ?? null);
    let savedNotice = false;
    let promptTools = false;
    pending = action;
    if (parked) dialog?.focus({ preventScroll: true });
    const source = primary;
    try {
      if (action === 'clip') {
        if (!region) return;
        notice = '';
        const saved = await saveClip(channel, att, region);
        if (saved) {
          savedNotice = true;
          restoreAfterNotice = trigger;
          tell(onSaved(saved));
        } else if (tools.missing) {
          promptTools = true;
        }
        return;
      }
      let piece: MediaPiece;
      let png: Promise<Blob>;
      if (isImage) {
        if (!image) return;
        if (!cropping && action === 'copy') {
          await copyAttachments([att], 'exact');
          if (primary === source) confirmCopy();
          return;
        }
        if (!hasCrop || !crop) return;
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
        await copyPng(png, att);
        if (primary !== source) return;
        if (isImage) confirmCopy();
        else if (copied) copied();
        else tell('Frame copied');
      } else {
        const saved = await savePiece(channel, piece, { file: await png, name: pieceFilename(att, piece) });
        savedNotice = true;
        restoreAfterNotice = trigger;
        tell(onSaved(saved));
      }
    } catch (err) {
      tell(err instanceof Error ? err.message : String(err));
    } finally {
      pending = undefined;
      await tick();
      const preferred: Array<HTMLElement | null | undefined> = [];
      if (savedNotice && typeof notice !== 'string') {
        preferred.push(noticeEl?.querySelector<HTMLElement>('button'));
      }
      if (promptTools) {
        preferred.push(dialog?.querySelector<HTMLElement>('[data-wzyrm-part="media-tools"] button:enabled'));
      }
      preferred.push(trigger);
      finishActionFocus(preferred, parked);
    }
  }
</script>

<svelte:window onkeyup={keyup} onblur={() => { option = flickKey = flickButton = false; }} />

{#snippet drag(file: Attachment | null, label: string, needsTools = false)}
  {@const unavailable = needsTools && tools.missing}
  <button type="button" class="drag" disabled={!file} draggable={!native && !!file && !unavailable}
    onpointerenter={() => native && file && !unavailable && prewarmDragAttachments([file])}
    onpointerdown={(e) => unavailable ? player?.showMediaTools() : file && beginNativePointerDrag(e, () => [file], { onError: tell })}
    onclick={() => unavailable && player?.showMediaTools()}
    ondragstart={(e) => !native && file && !unavailable && setBrowserAttachmentDragData(e, file)}
    title={label + ' to another app'} aria-label={label}>
    <Icon name="grip" size={14} /><span>{label}</span>
  </button>
{/snippet}

{#snippet copyImage()}
  {@const label = cropping ? 'Copy Crop' : 'Copy'}
  <button type="button" class="copy" class:copied disabled={busy || !image || (cropping && !hasCrop)}
    aria-label={label} title={`${label} (${isMacPlatform ? '⌘C' : 'Ctrl+C'})`} onclick={(e) => perform('copy', undefined, e)}>
    <Icon name={copied ? 'check' : 'copy'} size={15} />
    <span class="tool-label">{label}</span>
    {#if cropping}<kbd>{isMacPlatform ? '⌘C' : 'Ctrl+C'}</kbd>{/if}
    {#if copied}<span class="sr-only" role="status">{cropping ? 'Crop copied' : 'Image copied'}</span>{/if}
  </button>
{/snippet}

{#snippet offline(media: PreviewMedia)}
  <div class="offline" data-lightbox-nas-offline={!storageAvailable}>
    <Icon name="hard-drive" size={18} />
    {#if !storageAvailable}
      <p>This file is on {storageVolumeLabel || 'external storage'}, which is currently unavailable.</p>
      <button type="button" onclick={() => void onReconnectStorage()}>Reconnect</button>
    {:else}<p>This preview is unavailable.</p>{/if}
    <button type="button" onclick={() => media.reload()}>Try again</button>
  </div>
{/snippet}

{#snippet stage(content: Snippet)}
  <div class="stage" {@attach swipeStage} class:movie={att.kind === 'video'} data-lightbox-backdrop={!isImage || undefined} role="presentation"
    onpointerdown={(e) => pressedBackdrop = e.isPrimary && e.target === e.currentTarget}
    onclick={(e) => {
      if (pressedBackdrop && e.target === e.currentTarget && browsing && !picking && !document.fullscreenElement) onClose();
    }}>
    {#if position > 0 && browsing && !secondary}
      <button class="nav prev" type="button" aria-label="Previous" onclick={() => step(-1)}><Icon name="chevron-left" size={18} /></button>
    {/if}
    {@render content()}
    {#if position >= 0 && position < sequence.length - 1 && browsing && !secondary}
      <button class="nav next" type="button" aria-label="Next" onclick={() => step(1)}><Icon name="chevron-right" size={18} /></button>
    {/if}
    {#if notice}
      <div class="notice" bind:this={noticeEl} class:actionable={typeof notice !== 'string'} role="status">
        {#if swatch}<i style:background-color={swatch}></i>{/if}
        <SaveNotice {notice} />
        {#if typeof notice !== 'string' && notice.undo}
          <button type="button" class="underline underline-offset-2" disabled={busy} onclick={(e) => undoClip(e)}>Undo</button>
        {/if}
      </div>
    {/if}
  </div>
{/snippet}

{#snippet still()}
  {#if isImage}
    <LightboxCompare bind:this={viewer} {primary} {secondary} bind:view {backdrop} {flick} {picking}
      {cropping} {adjusting} {selectedIds} {selectedAttachments} {onToggle} {onClose} onDragError={tell}
      onPick={pickColor} onReadError={() => { eyedropper = option = false; tell('Could not read image pixels.'); }}>
      {#snippet status(media: PreviewMedia)}
        <ImagePreviewStatus {media} {storageAvailable} {storageVolumeLabel} {onReconnectStorage} />
      {/snippet}
      {#snippet overlay()}
        {#if image && primary.original}
          <CropOverlay width={image.naturalWidth} height={image.naturalHeight} bind:rect={crop} bind:adjusting />
        {/if}
      {/snippet}
    </LightboxCompare>
  {:else if primary.failed || att.source_offline}
    {@render offline(primary)}
  {:else if isPDF(att)}
    <DocumentPreview attachment={att} type="pdf" large />
  {:else}
    <div class="document">
      <FileTypeIcon filename={att.filename} localPath={att.linked_path} size={76} />
      <strong>{att.filename}</strong>
      <span class="meta">{att.metadata?.friendly_type || att.mime_type} · {formatBytes(att.size_bytes)}</span>
      {#if text}<div class="recognized">{text}</div>{/if}
    </div>
  {/if}
{/snippet}

<dialog bind:this={dialog} tabindex="-1" use:showDialog={{ afterClose: () => tick() }} aria-label={att.filename} data-wzyrm-part="lightbox" data-history-overlay
  data-peek={entry.peek || undefined} data-flick={flick || undefined}
  oncancel={(e) => { e.preventDefault(); dismiss(); }}>
  <header class:mac={tauriMac} data-tauri-drag-region>
    <button type="button" class="select" role="checkbox" aria-checked={selectedIds.has(att.id)} aria-label="Select current file"
      title={selectedIds.has(att.id) ? 'Deselect (X)' : 'Select (X)'} onclick={() => onToggle(att)}>
      <span>{#if selectedIds.has(att.id)}<Icon name="check" size={13} strokeWidth={2} />{/if}</span>
    </button>
    <strong title={att.filename} data-tauri-drag-region>{att.filename}</strong>
    {#if entry.peek}<span class="peek">Peek</span>{/if}
    {#if image && !secondary && primary.dimensionsKnown}<span class="meta dimensions">{primary.size.width} × {primary.size.height}</span>{/if}
    <span class="meta bytes">{formatBytes(att.size_bytes)}</span>
    {#if entry.item.channel_slug}
      <button type="button" class="channel" title={`#${entry.item.channel_slug}`}
        onclick={() => { onJumpChannel(entry.item.channel_slug!); onClose(); }}>#{entry.item.channel_slug}</button>
    {/if}
    <div class="spacer" data-tauri-drag-region></div>

    {#if isImage}
      {#if secondary}
        <button type="button" aria-label="Swap" title="Swap images (S)" onclick={() => reference && navigate(reference, true)}>
          <Icon name="swap" size={16} /><span class="tool-label">Swap</span>
        </button>
        <button type="button" class="flick" aria-label="Flick A/B" title="Hold to show B over A (\)" disabled={!secondary.image}
          aria-pressed={flick} onpointerdown={(e) => {
            if (!e.button) { e.currentTarget.setPointerCapture(e.pointerId); flickButton = true; }
          }}
          onpointerup={() => flickButton = false} onpointercancel={() => flickButton = false}
          onlostpointercapture={() => flickButton = false}
          onkeydown={(e) => { if (e.key === ' ' || e.key === 'Enter') { e.preventDefault(); flickButton = true; } }}
          onkeyup={() => flickButton = false} onblur={() => flickButton = false}>
          <Icon name="layers" size={16} /><span class="tool-label">Flick A/B</span>
        </button>
      {:else if !primary.failed}
        {#if text}
          <button type="button" aria-label="Text" aria-pressed={showText} title="Recognized text"
            onclick={() => { showText = !showText; cropping = adjusting = false; }}>
            <Icon name="file-text" size={15} /><span class="tool-label">Text</span>
          </button>
        {/if}
        {#if primary.corsMode}
          <button type="button" aria-label="Crop" aria-pressed={cropping} title="Crop (C)" onclick={toggleCrop}>
            <Icon name="crop" size={15} /><span class="tool-label">Crop</span>
          </button>
        {/if}
      {/if}
      {#if !cropping}
        {#if !primary.failed && primary.corsMode}
          <button type="button" aria-pressed={picking} aria-label="Eyedropper"
            title={`Eyedropper (E or hold ${isMacPlatform ? 'Option' : 'Alt'})`} onclick={() => eyedropper = !eyedropper}>
            <Icon name="pipette" size={16} /><span class="tool-label">Eyedropper</span>
          </button>
        {/if}
        {#if multiple && alternatives.length}
          <button type="button" aria-label={secondary ? 'Exit Compare' : 'Compare'} aria-pressed={!!secondary}
            title={secondary ? 'Exit Compare' : 'Compare images. Shift-click a thumbnail to choose B.'} onclick={toggleCompare}>
            <Icon name="compare" size={16} /><span class="tool-label">{secondary ? 'Exit Compare' : 'Compare'}</span>
          </button>
        {/if}
        {#if !primary.failed}
          <span class="divider"></span>
          {@render copyImage()}
        {/if}
      {/if}
    {:else if att.kind === 'video' && !primary.failed}
      {#if primary.corsMode}
        <button type="button" aria-label="Copy Frame" data-tip disabled={!video || busy} onclick={(e) => perform('copy', undefined, e)}>
          <Icon name="copy" size={14} /><span class="tool-label">Copy Frame</span>
        </button>
        <button type="button" aria-label="Save Frame" title="Save Frame" disabled={!video || busy} onclick={(e) => perform('save', undefined, e)}>
          <Icon name="bookmark" size={14} /><span class="tool-label">Save Frame</span>
        </button>
      {/if}
      <button type="button" aria-pressed={trimming} title="Trim video (I / O)" onclick={e => {
        trimming = !trimming;
        if (e.detail) dialog.focus({ preventScroll: true });
      }}>
        <Icon name="scissors" size={14} />Trim
      </button>
    {/if}
    {#if !att.source_offline && !cropping}{@render drag(att, 'Drag')}{/if}
    {#if browsing}
      <button type="button" title={shelfCombo ? `Add to Shelf (${formatComboDisplay(shelfCombo)})` : 'Add to Shelf'} aria-label="Add to Shelf"
        aria-keyshortcuts={shelfCombo.replace('Mod+', isMacPlatform ? 'Meta+' : 'Control+') || undefined} onclick={() => onShelf(entry.item, att, tell)}>
        <Icon name="layers" size={16} />
      </button>
    {/if}
    <button type="button" title="Info" aria-label="Info" onclick={() => onInspect(att, entry.item)}>
      <Icon name="info" size={16} />
    </button>
    <button type="button" title="Download original" aria-label="Download original" onclick={() => onDownload(att)}>
      <Icon name="download" size={16} />
    </button>
    <span class="divider"></span>
    <button class="close" type="button" data-shortcut="Esc" aria-label="Close lightbox" onclick={onClose}><Icon name="x" size={17} /></button>
  </header>

  <div class="body">
    {#if att.kind === 'video' && !primary.failed}
      {#await import('./VideoPlayer.svelte') then { default: Player }}
        {#key `${att.id}:${primary.corsMode}:${primary.retry}`}
          <Player bind:this={player} bind:trimming {att} {initial} {initialTimestampMs} src={primary.src} corsMode={primary.corsMode} {stage}
            onReady={(node) => video = node} onError={handleVideoError} onNotice={tell}>
            {#snippet clipActions(clip: Attachment | null, region: Region)}
              {@render drag(clip, 'Drag Clip', true)}
              <button type="button" class="primary" disabled={!clip || busy} aria-busy={pending === 'clip'}
                aria-live="polite" onclick={(e) => perform('clip', region, e)}>{pending === 'clip' ? 'Saving clip…' : 'Save Clip'}</button>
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
        <button type="button" onclick={async (e) => {
          const done = copyFeedback(e);
          if (await copyTextWithFallback(text, att.item_id, att.id)) done();
          else tell('Copy failed');
        }}>
          <Icon name="copy" size={14} />Copy recognized text
        </button>
        <div class="recognized" bind:this={recognized}>{text}</div>
      </aside>
    {/if}
  </div>

  {#if cropping && !primary.failed}
    <footer class="crop-tools" aria-label="Crop tools">
      <span class="meta">{crop?.w && crop.h ? `${crop.w} × ${crop.h}` : 'Drag to select a crop'}</span>
      <button type="button" disabled={!crop} onclick={(e) => {
        const fromReset = document.activeElement === e.currentTarget;
        crop = null;
        if (fromReset) restoreDialogFocus(dialog, [dialog?.querySelector<HTMLElement>('button[aria-label="Crop image"]')]);
      }}>Reset</button>
      <span class="divider"></span>
      {@render copyImage()}
      {@render drag(rendered?.file ?? null, 'Drag Crop')}
      <button class="primary" type="button" disabled={!hasCrop || busy} onclick={(e) => perform('save', undefined, e)}>Save Crop</button>
    </footer>
  {:else if !trimming && (multiple || isImage)}
    <footer class="tools" aria-label="Preview tools">
      <div class="tools-left">
        {#if multiple}
          <button type="button" aria-label="Filmstrip" title="Filmstrip (F)" aria-pressed={stripOpen} onclick={() => stripOpen = !stripOpen}>
            <Icon name="filmstrip" size={16} />
          </button>
          <span class="meta count" style:--digits={String(items.length).length}>{index + 1} / {items.length}</span>
        {/if}
        {#if isImage && !primary.failed}
          {#if multiple}<span class="divider"></span>{/if}
          <div class="backdrops" role="group" aria-label="Image background">
            {#each Object.entries(backdrops) as [key, label]}
              <button type="button" aria-pressed={key === backdrop} title={label} aria-label={label}
                onclick={() => setBackdrop(key as Backdrop)}><i class={key}></i></button>
            {/each}
          </div>
        {/if}
      </div>
      {#if multiple && stripOpen}
        <LightboxFilmstrip {items} activeId={att.id} compareId={secondary?.file.id} {selectedIds} {selectedAttachments}
          onChoose={choose} {onToggle} onDragError={tell} />
      {/if}
      {#if isImage && !primary.failed}
        <div class="zoom" role="group" aria-label="Zoom">
          <button type="button" aria-label="Zoom out" title="Zoom out (-)" disabled={!view} onclick={() => viewer?.zoom('out')}>
            <Icon name="minus" size={15} />
          </button>
          <output aria-label="Zoom level">{view ? Math.round(scale * 100) + '%' : 'Fit'}</output>
          <button type="button" aria-label="Zoom in" title="Zoom in (+)" disabled={scale >= maxScale(frame)} onclick={() => viewer?.zoom('in')}>
            <Icon name="plus" size={15} />
          </button>
          <span class="divider"></span>
          <button class="fit" type="button" title={view ? 'Fit (0)' : 'Actual size (1)'}
            onclick={() => viewer?.zoom(view ? 'fit' : 'actual')}>{view ? 'Fit' : '1:1'}</button>
        </div>
      {/if}
    </footer>
  {/if}
</dialog>

<style>
  dialog[open] {
    display: flex; flex-direction: column; margin: 0; width: 100vw; max-width: none;
    height: 100dvh; max-height: none; overflow: hidden; background: var(--bg-media);
    color: var(--ink-primary); font-size: 12px;
  }
  header, footer, button, .tools-left, .backdrops, .zoom, .notice { display: flex; align-items: center; gap: 5px; }
  header, footer {
    background: var(--bg-elevated); flex: none; padding: 6px 12px; min-height: 44px;
    user-select: none; white-space: nowrap;
  }
  header { border-bottom: 1px solid var(--border-hairline); gap: 3px; }
  header.mac { height: var(--titlebar-height); min-height: 0; padding-block: 0; padding-left: var(--traffic-light-inset); }
  strong, .channel { display: block; overflow: hidden; text-overflow: ellipsis; }
  header strong { font-size: 13px; font-weight: 500; letter-spacing: -0.015em; margin-inline: 2px 6px; }
  .channel { max-width: 15vw; }
  .meta, kbd, .zoom, .peek {
    font: 11px var(--font-mono); font-variant-numeric: tabular-nums; color: var(--ink-secondary); white-space: nowrap;
  }
  .meta { padding-inline: 4px; }
  .peek { padding: 3px 6px; background: var(--bg-subtle); border-radius: 4px; }
  .spacer { flex: 1; height: 28px; min-width: 6px; }
  .divider { height: 16px; width: 1px; margin-inline: 5px; background: var(--border-subtle); }
  button {
    flex: none; cursor: pointer; min-height: 30px; padding: 0 8px; justify-content: center;
    color: var(--ink-secondary); font-weight: 500; border-radius: var(--radius-control);
    transition: background-color 100ms;
  }
  button:enabled:hover, button[aria-pressed="true"] { background: var(--bg-hover); color: var(--ink-primary); }
  header button[aria-pressed="true"], .copy.copied { background: var(--accent-soft); color: var(--accent); }
  button:focus-visible { outline: 2px solid var(--accent); }
  button:disabled { opacity: .55; cursor: default; }
  .select { padding: 0 6px; }
  .select span { display: grid; place-items: center; width: 18px; height: 18px; border-radius: 5px; border: 1px solid var(--ink-muted); }
  .select[aria-checked="true"] span { background: var(--accent); color: var(--accent-fg); border-color: var(--accent); }
  .primary { background: var(--action-primary-bg); color: var(--action-primary-ink); }
  button.primary:enabled:hover { background: var(--action-primary-hover); color: var(--action-primary-ink); }
  .drag:enabled { cursor: grab; touch-action: none; }
  .drag:active { cursor: grabbing; }
  .flick { touch-action: none; }
  .body, .stage { flex: 1; min-height: 0; min-width: 0; display: flex; }
  .stage { align-items: center; justify-content: center; position: relative; overflow: clip; }
  .movie { container-type: size; padding: 16px; }
  :global(:fullscreen) .movie .nav { display: none; }
  .nav, .offline, .notice, .document { color: var(--ink-primary); background: var(--bg-elevated); }
  .nav {
    position: absolute; z-index: 1; width: 32px; height: 32px; border-radius: 50%; padding: 0;
    border: 1px solid var(--border-subtle); opacity: .86; transition: opacity 100ms;
  }
  .nav:hover, .nav:focus-visible { opacity: 1; }
  .prev { left: 12px; }
  .next { right: 12px; }
  .notice {
    position: absolute; top: 14px; max-width: 95%; padding: 7px 12px; gap: 8px;
    border-radius: var(--radius-card); box-shadow: var(--shadow-toolbar); pointer-events: none;
  }
  .notice.actionable { pointer-events: auto; }
  .notice i, .backdrops i { width: 16px; height: 16px; border-radius: 4px; border: 1px solid var(--sample-edge); background-clip: border-box; }
  .offline, .document { padding: 20px; border-radius: var(--radius-overlay); max-width: min(360px, 85%); text-align: center; }
  .document { display: flex; flex-direction: column; align-items: center; gap: 10px; max-width: min(660px, 88%); max-height: 90%; }
  .document strong { max-width: 100%; white-space: nowrap; }
  .offline button { display: inline-flex; border: 1px solid var(--border-subtle); margin-top: 10px; }
  aside { background: var(--bg-canvas); width: min(340px, 38vw); padding: 12px; display: flex; flex-direction: column; }
  .recognized { margin-top: 8px; user-select: text; white-space: pre-wrap; overflow: auto; overflow-wrap: anywhere; padding: 4px 8px; font-size: 13px; line-height: 1.6; text-align: left; }
  footer { border-top: 1px solid var(--border-hairline); }
  .crop-tools { justify-content: center; flex-wrap: wrap; }
  kbd { border: 1px solid var(--border-strong); padding: 1px 4px; border-radius: 4px; }
  .tools {
    display: grid; grid-template-columns: 210px minmax(0, 1fr) 210px;
    gap: 12px; padding-block: 6px;
  }
  .tools-left { grid-column: 1; gap: 2px; }
  .count { box-sizing: content-box; width: calc((2 * var(--digits) + 3) * 1ch); text-align: end; }
  .tools-left button { padding-inline: 7px; }
  .backdrops, .zoom { gap: 1px; }
  .backdrops button, .zoom button { padding: 0; width: 26px; }
  .backdrops button[aria-pressed="true"] { background: transparent; }
  .backdrops button[aria-pressed="true"] i { outline: 2px solid var(--accent); outline-offset: 2px; }
  .dark { background: var(--bg-media); }
  .light { background: var(--media-light); }
  .checkerboard { background: var(--media-checker) 0 0 / 8px 8px; }
  .gray { background: var(--media-gray); }
  .zoom { grid-column: 3; justify-content: flex-end; font-size: 12px; }
  .zoom output { width: 54px; text-align: center; color: var(--ink-primary); }
  .zoom .fit { width: 42px; }
  @media (max-width: 1120px) {
    .channel, .bytes { display: none; }
  }
  @media (max-width: 960px) {
    .dimensions, header .drag span, header .tool-label { display: none; }
  }
  @media (max-width: 780px) {
    .tools { grid-template-columns: minmax(0, 1fr) auto; gap: 4px; }
    .zoom { grid-column: 2; grid-row: 1; }
    .tools :global(.filmstrip) { grid-column: 1 / -1; grid-row: 2; }
  }
  @media (max-width: 680px) {
    header, footer { gap: 1px; padding: 4px 6px; }
    kbd, header .divider, .count { display: none; }
    button { min-height: 36px; padding-inline: 6px; }
    .body { flex-direction: column; }
    .movie { padding: 6px; }
    aside { width: 100%; max-height: 42%; }
    .prev { left: 5px; }
    .next { right: 5px; }
  }
  @media (max-width: 450px) {
    header { position: relative; flex-wrap: wrap; justify-content: center; gap: 0; }
    header strong { flex: 1; margin-right: 36px; }
    header .peek { position: absolute; right: 44px; top: 12px; }
    [data-peek] header strong { margin-right: 86px; }
    .close { position: absolute; right: 6px; top: 4px; }
    header button { min-width: 34px; }
    .spacer { flex-basis: 100%; height: 0; }
    .crop-tools .meta { width: 100%; text-align: center; }
    footer .divider { display: none; }
    .backdrops button { width: 24px; }
    .zoom output { width: 44px; }
    .zoom .fit { width: 34px; }
  }
  @media (max-width: 360px) { .crop-tools .copy .tool-label { display: none; } }
  @media (pointer: coarse) and (width < 64rem) {
    .nav { width: 44px; height: 44px; }
    header button { min-height: 44px; min-width: min(44px, 12vw); }
    header .drag { display: none; }
  }
  @media (pointer: coarse) and (max-width: 450px) { header strong { margin-right: 44px; } }
</style>
