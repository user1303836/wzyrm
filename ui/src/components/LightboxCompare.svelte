<script module lang="ts">
  import type { Attachment } from '../lib/types';
  import { resolveAssetUrl } from '../lib/api';
  import { appendAssetQueryParam, withCorsParam } from '../lib/assetUrl';
  import { transformFor, type View } from '../lib/lightboxZoom';

  export type Backdrop = 'dark' | 'light' | 'checkerboard' | 'gray';

  export class PreviewMedia {
    file: Attachment;
    image = $state.raw<HTMLImageElement>();
    corsMode = $state<'anonymous' | undefined>('anonymous');
    failed = $state(false);
    retry = $state(0);
    width = $state(0);
    height = $state(0);

    constructor(file: Attachment) {
      this.file = file;
    }

    get src() {
      let url = resolveAssetUrl(this.file.content_url);
      if (this.corsMode) url = withCorsParam(url);
      return this.retry ? appendAssetQueryParam(url, 'retry', String(this.retry)) : url;
    }

    get size() {
      return { width: this.image?.naturalWidth || 1, height: this.image?.naturalHeight || 1 };
    }

    frame(peer?: PreviewMedia) {
      return {
        image: this.size, peer: peer?.image && peer.size,
        viewport: { width: this.width || 1, height: this.height || 1 }
      };
    }

    error(available: boolean) {
      this.image = undefined;
      if (this.corsMode && available && !this.file.source_offline) this.corsMode = undefined;
      else this.failed = true;
    }

    reload() {
      this.failed = false;
      this.corsMode = 'anonymous';
      this.retry++;
    }
  }
</script>

<script lang="ts">
  import type { Snippet } from 'svelte';
  import {
    actualSize, doubleClickZoom, nextScale, panBy, pinchZoom, zoomAt, type Point
  } from '../lib/lightboxZoom';
  import { gridSize, pixelAt, pixelReader } from '../lib/eyedropper';
  import { attachmentDragProps } from '../lib/native';
  import Icon from './Icon.svelte';

  let {
    primary, secondary, view = $bindable(), backdrop, flick, picking, cropping, adjusting,
    selectedIds, selectedAttachments, onToggle, onError, onDragError, onClose, onPick, onReadError, overlay, offline
  }: {
    primary: PreviewMedia;
    secondary?: PreviewMedia;
    view: View;
    backdrop: Backdrop;
    flick: boolean;
    picking: boolean;
    cropping: boolean;
    adjusting: boolean;
    selectedIds: Set<string>;
    selectedAttachments: Attachment[];
    onDragError: (message: string) => void;
    onToggle: (file: Attachment) => void;
    onError: (media: PreviewMedia) => void;
    onClose: () => void;
    onPick: (hex: string) => void;
    onReadError: () => void;
    overlay: Snippet;
    offline: Snippet<[PreviewMedia]>;
  } = $props();

  let animated = $state.raw<PreviewMedia>();
  let drag = $state.raw<{ pointer: number; start: Point; media: PreviewMedia; view: View }>();
  let pressedBlank = false;
  let cursor = $state.raw<{ media: PreviewMedia; point: Point }>();
  let loupe = $state.raw<{ x: number; y: number; hex: string; rgb: string; pixels: ImageData }>();
  let canvas = $state<HTMLCanvasElement>();
  const readers = new WeakMap<HTMLImageElement, ReturnType<typeof pixelReader>>();
  const panes = $derived(secondary ? [primary, secondary] : [primary]);
  const inspecting = $derived(picking && !drag && !cropping && !flick);

  export function isDragging() { return !!drag; }

  function frameFor(media: PreviewMedia) {
    return media.frame(media === primary ? secondary : primary);
  }

  export function zoom(action: 'in' | 'out' | 'fit' | 'actual') {
    if (!primary.image || adjusting) return;
    const frame = frameFor(primary);
    const scale = transformFor(frame, view).scale;
    animated = cropping || picking ? undefined : primary;
    if (action === 'fit') view = null;
    else if (action === 'actual') view = actualSize(frame, view);
    else view = zoomAt(frame, view, nextScale(frame, scale, action === 'in' ? 1 : -1));
  }

  function anchor(node: HTMLElement, position: Point) {
    const rect = node.getBoundingClientRect();
    return { x: position.x - rect.left - rect.width / 2, y: position.y - rect.top - rect.height / 2 };
  }

  function gestures(node: HTMLElement, media: PreviewMedia) {
    let gesture: { scale: number; anchor: Point; view: View } | undefined;
    let wheelZoomUntil = 0;

    function wheel(e: WheelEvent) {
      if (!media.image) return;
      e.preventDefault();
      if (adjusting || drag || gesture) return;
      animated = undefined;
      const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? node.clientHeight : 1;
      const pinch = e.ctrlKey || e.metaKey;
      if (pinch || e.deltaMode !== 0 || !view || e.timeStamp < wheelZoomUntil) {
        if (!pinch) wheelZoomUntil = e.timeStamp + 150;
        view = pinchZoom(frameFor(media), view, Math.exp(-e.deltaY * unit * (e.ctrlKey ? 0.01 : 0.0025)), anchor(node, e));
      } else {
        view = panBy(frameFor(media), view, { x: -e.deltaX, y: -e.deltaY });
      }
    }

    function pinch(event: Event) {
      const e = event as MouseEvent & { scale: number };
      if (e.type === 'gesturestart') {
        if (!media.image || adjusting || drag) return;
        const point = e.clientX || e.clientY ? { x: e.clientX, y: e.clientY } : cursor?.point;
        // WKWebView can target the document instead of the element under the trackpad.
        const target = e.target instanceof Element && e.target !== document.body && e.target !== document.documentElement ? e.target :
          point ? document.elementFromPoint(point.x, point.y) : primary.image;
        if (!node.contains(target ?? null)) return;
        e.preventDefault();
        gesture = { scale: e.scale || 1, anchor: point ? anchor(node, point) : { x: 0, y: 0 }, view };
      } else if (gesture) {
        e.preventDefault();
        if (e.type === 'gestureend') { gesture = undefined; return; }
        animated = undefined;
        view = pinchZoom(frameFor(media), gesture.view, e.scale / gesture.scale, gesture.anchor);
      }
    }

    const reset = () => gesture = undefined;
    const events = ['gesturestart', 'gesturechange', 'gestureend'];
    node.addEventListener('wheel', wheel, { passive: false });
    for (const type of events) window.addEventListener(type, pinch, { capture: true, passive: false });
    window.addEventListener('blur', reset);
    return { destroy() {
      if (drag?.media === media) drag = undefined;
      if (cursor?.media === media) cursor = undefined;
      if (animated === media) animated = undefined;
      node.removeEventListener('wheel', wheel);
      for (const type of events) window.removeEventListener(type, pinch, true);
      window.removeEventListener('blur', reset);
    } };
  }

  function start(e: PointerEvent, media: PreviewMedia) {
    pressedBlank = false;
    if (!e.isPrimary || e.button || cropping || inspecting || flick || !(e.target instanceof HTMLElement)) return;
    pressedBlank = e.target === e.currentTarget;
    if (!view || !media.image || !(e.target instanceof HTMLImageElement || pressedBlank)) return;
    e.target.setPointerCapture(e.pointerId);
    drag = { pointer: e.pointerId, start: { x: e.clientX, y: e.clientY }, media, view };
    animated = undefined;
  }

  function move(e: PointerEvent, media: PreviewMedia) {
    if (drag && e.pointerId === drag.pointer) {
      const delta = { x: e.clientX - drag.start.x, y: e.clientY - drag.start.y };
      if (Math.hypot(delta.x, delta.y) > 2) pressedBlank = false;
      view = panBy(frameFor(drag.media), drag.view, delta);
      cursor = undefined;
    } else if (!e.buttons) {
      cursor = e.target === media.image ? { media, point: { x: e.clientX, y: e.clientY } } : undefined;
    }
  }

  function end(e: PointerEvent) {
    if (drag?.pointer === e.pointerId) drag = undefined;
    if (e.type === 'pointercancel') pressedBlank = false;
  }

  function sample(media: PreviewMedia, point: Point) {
    const image = media.image;
    if (!image || !media.corsMode) return;
    const cell = pixelAt(point, image.getBoundingClientRect(), media.size);
    if (!cell) return;
    try {
      let read = readers.get(image);
      if (!read) {
        read = pixelReader(image);
        readers.set(image, read);
      }
      return read(cell);
    } catch {
      onReadError();
    }
  }

  $effect(() => {
    if (!inspecting || !cursor || !panes.includes(cursor.media)) {
      loupe = undefined;
      return;
    }
    const { media, point } = cursor;
    // Resample on pan and resize even when the pointer hasn't moved.
    void view;
    void frameFor(media);
    const frame = requestAnimationFrame(() => {
      const color = sample(media, point);
      const x = Math.max(6, point.x + 178 <= innerWidth ? point.x + 20 : point.x - 172);
      const y = Math.max(6, Math.min(innerHeight - 202, point.y - 74));
      loupe = color && { x, y, ...color };
    });
    return () => cancelAnimationFrame(frame);
  });

  $effect(() => {
    if (loupe && canvas) canvas.getContext('2d')?.putImageData(loupe.pixels, 0, 0);
  });

  function click(e: MouseEvent, media: PreviewMedia) {
    if (inspecting && e.target === media.image) {
      const color = sample(media, e);
      if (color) onPick(color.hex);
    } else if (pressedBlank && e.target === e.currentTarget && !picking && !cropping && !flick) onClose();
    pressedBlank = false;
  }

  function doubleClick(e: MouseEvent & { currentTarget: HTMLElement }, media: PreviewMedia) {
    if (e.target !== media.image || cropping || picking || drag) return;
    animated = primary;
    view = doubleClickZoom(frameFor(media), view, anchor(e.currentTarget, e));
  }
</script>

<svelte:window onblur={() => { drag = undefined; pressedBlank = false; cursor = undefined; }} />

{#snippet picture(media: PreviewMedia, mirror = false)}
  {@const transform = transformFor(frameFor(media), view)}
  {#key `${media.corsMode}:${media.retry}`}
    <img crossorigin={media.corsMode} src={media.src} alt={mirror ? '' : media.file.filename}
      {...mirror || view || picking || cropping || adjusting || flick
        ? { draggable: false } : attachmentDragProps(media.file, onDragError, selectedAttachments)}
      class:mirror class:sharp={transform.scale >= 2}
      class:hidden={mirror ? !flick : media === primary && flick}
      onload={(e) => { if (!mirror && e.currentTarget instanceof HTMLImageElement) media.image = e.currentTarget; }}
      onerror={() => { if (!mirror) onError(media); }}
      style:width={media.size.width + 'px'} style:height={media.size.height + 'px'}
      style:visibility={media.image ? undefined : 'hidden'}
      style:--scale={transform.scale}
      style:transform={`translate3d(calc(-50% + ${transform.x}px), calc(-50% + ${transform.y}px), 0) scale(${transform.scale})`} />
  {/key}
{/snippet}

<div class="panes" class:compare={secondary} class:smooth={animated === primary && !cropping && !inspecting} class:zoomed={view} class:dragging={drag}
  class:inspecting data-backdrop={backdrop}>
  {#each panes as media, i (media)}
    {@const transform = transformFor(frameFor(media), view)}
    {@const showing = secondary && flick ? secondary : media}
    <section data-pane={i ? 'B' : 'A'} aria-label={media.file.filename}>
      {#if secondary}
        <div class="caption">
          <b>{i || flick ? 'B' : 'A'}</b>
          <span title={showing.file.filename}>{showing.file.filename}</span>
          {#if showing.image}
            <small>{showing.image.naturalWidth} × {showing.image.naturalHeight}</small>
            <small class="scale">{Math.round(transformFor(frameFor(showing), view).scale * 100)}%</small>
          {/if}
          <button type="button" aria-pressed={selectedIds.has(showing.file.id)} onclick={() => onToggle(showing.file)}
            aria-label={`${selectedIds.has(showing.file.id) ? 'Deselect' : 'Select'} ${showing.file.filename}`}>
            {#if selectedIds.has(showing.file.id)}<Icon name="check" size={13} strokeWidth={2} />{/if}
          </button>
        </div>
      {/if}
      <div class="surface" role="presentation" data-lightbox-backdrop
        use:gestures={media} bind:clientWidth={media.width} bind:clientHeight={media.height}
        onpointerdown={(e) => start(e, media)} onpointermove={(e) => move(e, media)}
        onpointerup={end} onpointercancel={end} onlostpointercapture={end} onpointerleave={() => cursor = undefined}
        onclick={(e) => click(e, media)} ondblclick={(e) => doubleClick(e, media)}>
        {#if media.failed}
          {@render offline(media)}
        {:else}
          {@render picture(media)}
          {#if !i && secondary && !secondary.failed}{@render picture(secondary, true)}{/if}
          {#if !i && cropping && media.image}
            <div class="overlay" style:width={media.image.naturalWidth * transform.scale + 'px'}
              style:height={media.image.naturalHeight * transform.scale + 'px'}
              style:transform={`translate(calc(-50% + ${transform.x}px), calc(-50% + ${transform.y}px))`}>
              {@render overlay()}
            </div>
          {/if}
        {/if}
      </div>
    </section>
  {/each}
</div>
{#if loupe}
  <div class="loupe" style:left={loupe.x + 'px'} style:top={loupe.y + 'px'}>
    <div class="lens">
      <canvas bind:this={canvas} width={gridSize} height={gridSize}></canvas>
      <span class="crosshair" aria-hidden="true">
        <svg width="36" height="36" viewBox="0 0 36 36">
          <path d="M0 18h11m14 0h11M18 0v11m0 14v11" stroke="var(--crop-outline)" stroke-opacity=".7" stroke-width="4" />
          <path d="M0 18h11m14 0h11M18 0v11m0 14v11" stroke="var(--crop-line)" stroke-width="2" />
        </svg>
      </span>
    </div>
    <div class="readout">
      <i style:background-color={loupe.hex}></i>
      <strong>{loupe.hex}</strong>
      <span>RGB {loupe.rgb}</span>
    </div>
  </div>
{/if}

<style>
  .panes { flex: 1; height: 100%; min-width: 0; display: grid; grid-template-columns: minmax(0, 1fr); user-select: none; }
  .compare { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 1px; background: var(--border-subtle); }
  section { display: flex; min-height: 0; flex-direction: column; }
  .surface {
    position: relative; flex: 1; overflow: clip; min-height: 0; touch-action: none;
    display: grid; place-items: center; background: var(--bg-media);
  }
  [data-backdrop="light"] .surface { background: var(--media-light); }
  [data-backdrop="gray"] .surface { background: var(--media-gray); }
  [data-backdrop="checkerboard"] .surface { background: var(--bg-frame); }
  [data-backdrop="checkerboard"] img { background: var(--media-checker) 0 0 / calc(20px / var(--scale)) calc(20px / var(--scale)); }
  .caption {
    display: flex; align-items: center; gap: 10px; padding: 0 14px; height: 34px; flex: none;
    color: var(--ink-secondary); background: var(--bg-sidebar); border-bottom: 1px solid var(--border-hairline);
  }
  .caption b { font-size: 12px; font-weight: 600; color: var(--ink-primary); }
  @media (width > 560px) {
    .caption b { flex: 0 0 1em; text-align: center; }
    .scale { flex: none; min-width: 5ch; text-align: end; }
  }
  .caption span { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; margin-right: auto; }
  small { font: 11px var(--font-mono); font-variant-numeric: tabular-nums; white-space: nowrap; }
  .caption button { flex: none; display: grid; place-items: center; border-radius: 5px; border: 1px solid var(--ink-muted); width: 17px; height: 17px; cursor: pointer; }
  .caption button[aria-pressed="true"] { background: var(--accent); border-color: var(--accent); color: var(--accent-fg); }
  img, .overlay { position: absolute; top: 50%; left: 50%; max-width: none; max-height: none; }
  img { cursor: zoom-in; }
  img.sharp, canvas { image-rendering: pixelated; }
  .zoomed img { cursor: grab; }
  .dragging img { cursor: grabbing; }
  .inspecting img { cursor: crosshair; }
  .mirror { pointer-events: none; }
  .hidden { display: none; }
  @media (prefers-reduced-motion: no-preference) {
    .smooth img { transition: transform 120ms ease-out; }
  }
  @media (max-width: 820px) { small:first-of-type { display: none; } }
  @media (max-width: 560px) { .caption { gap: 6px; padding: 0 7px; } small { display: none; } }
  .loupe {
    position: fixed; width: 152px; display: flex; flex-direction: column; align-items: center;
    z-index: 4; gap: 6px; pointer-events: none; font: 11px var(--font-mono); font-variant-numeric: tabular-nums;
  }
  .lens {
    position: relative; border-radius: 50%; overflow: hidden; border: 3px solid var(--bg-elevated);
    box-shadow: var(--shadow-popover); background: var(--media-checker) 0 0 / 12px 12px;
  }
  canvas { width: 132px; height: 132px; display: block; }
  .lens::before {
    position: absolute; content: ''; inset: 0;
    background: linear-gradient(to right, var(--media-grid) 1px, transparent 1px),
      linear-gradient(to bottom, var(--media-grid) 1px, transparent 1px);
    background-size: 12px 12px;
  }
  .crosshair { position: absolute; inset: 60px; border: 1px solid var(--crop-line); outline: 1px solid var(--crop-outline); }
  .crosshair svg { position: absolute; top: -13px; left: -13px; }
  .readout {
    width: 100%; min-width: calc(38px + 17ch);
    display: grid; grid-template-columns: 24px minmax(17ch, 1fr); gap: 2px 6px; align-items: center;
    padding: 7px clamp(4px, (122px - 17ch) / 2, 10px); border-radius: var(--radius-card); background: var(--bg-elevated);
    color: var(--ink-secondary); box-shadow: var(--shadow-toolbar); white-space: nowrap;
  }
  .readout i { width: 24px; height: 24px; grid-row: span 2; border-radius: 4px; border: 1px solid var(--border-subtle); }
  .readout strong { font-size: 13px; font-weight: 600; color: var(--ink-primary); }
</style>
