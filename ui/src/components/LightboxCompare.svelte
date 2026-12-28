<script module lang="ts">
  export type Backdrop = 'dark' | 'light' | 'checkerboard' | 'gray';
</script>

<script lang="ts">
  import { untrack, type Snippet } from 'svelte';
  import type { Attachment } from '../lib/types';
  import type { Layer, PreviewMedia } from '../lib/previewMedia.svelte';
  import { needsOriginal } from '../lib/imagePreview';
  import {
    actualSize, doubleClickZoom, nextScale, panBy, pinchZoom, snapViewToFit, transformFor, zoomAt, type Point, type View
  } from '../lib/lightboxZoom';
  import { gridSize, pixelAt, pixelReader } from '../lib/eyedropper';
  import { attachmentDragProps } from '../lib/native';
  import Icon from './Icon.svelte';

  let {
    primary, secondary, view = $bindable(), backdrop, flick, picking, cropping, adjusting,
    handoffSrc, handoffCors = false,
    selectedIds, selectedAttachments, onToggle, onDragError, onClose, onPick, onReadError, overlay, status
  }: {
    primary: PreviewMedia;
    secondary?: PreviewMedia;
    view: View;
    backdrop: Backdrop;
    flick: boolean;
    picking: boolean;
    cropping: boolean;
    adjusting: boolean;
    handoffSrc?: string;
    handoffCors?: boolean;
    selectedIds: Set<string>;
    selectedAttachments: Attachment[];
    onDragError: (message: string) => void;
    onToggle: (file: Attachment) => void;
    onClose: () => void;
    onPick: (hex: string) => void;
    onReadError: () => void;
    overlay: Snippet;
    status: Snippet<[PreviewMedia]>;
  } = $props();

  let animated = $state.raw<PreviewMedia>();
  let drag = $state.raw<{ pointer: number; start: Point; media: PreviewMedia; view: View }>();
  let pressedBlank = false;
  let blankStart: { pointer: number; x: number; y: number } | undefined;
  let touchActive = false;
  let cursor = $state.raw<{ media: PreviewMedia; point: Point }>();
  let loupe = $state.raw<{ x: number; y: number; hex: string; rgb: string; pixels: ImageData }>();
  let canvas = $state<HTMLCanvasElement>();
  const readers = new WeakMap<HTMLImageElement, ReturnType<typeof pixelReader>>();
  const panes = $derived(secondary ? [primary, secondary] : [primary]);
  const inspecting = $derived(picking && !drag && !cropping && !flick);

  export function isDragging() { return !!drag; }
  export function cancelBlankTap() { pressedBlank = false; blankStart = undefined; }

  function frameFor(media: PreviewMedia) {
    return media.frame(media === primary ? secondary : primary);
  }

  async function ready(media: PreviewMedia, layer: Layer, img: Element) {
    const previous = await media.ready(layer, img);
    // The first decoded layer can precede the hub's original dimensions.
    if (view && view.source === previous) view = { ...view, source: media.size };
  }

  $effect(() => {
    for (const media of panes) {
      const scale = view ? transformFor(frameFor(media), view).scale : null;
      const precision = picking || (cropping && media === primary);
      if (needsOriginal(media.current?.tier ?? 'thumb', media.size, media.image?.naturalWidth ?? 0, scale, precision)) {
        untrack(() => media.upgrade());
      }
    }
  });

  export function zoom(action: 'in' | 'out' | 'fit' | 'actual') {
    if (adjusting || (!primary.image && action !== 'actual')) return;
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
    const stop = media.start();
    let gesture: { scale: number; anchor: Point; view: View } | undefined;
    let fingers: typeof gesture;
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
      if (fingers) return;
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

    let touchStartPoint: Point | undefined;

    function touch(e: TouchEvent) {
      touchActive = e.touches.length > 0;
      if (e.type === 'touchcancel' || e.touches.length > 1) {
        pressedBlank = false;
        blankStart = undefined;
      } else if (e.touches.length === 1) {
        const pt = e.touches[0];
        if (e.type === 'touchstart') {
          touchStartPoint = { x: pt.clientX, y: pt.clientY };
        } else if (e.type === 'touchmove' && touchStartPoint &&
            Math.hypot(pt.clientX - touchStartPoint.x, pt.clientY - touchStartPoint.y) > 4) {
          pressedBlank = false;
          blankStart = undefined;
        }
      } else {
        touchStartPoint = undefined;
      }

      if (e.touches.length !== 2 || !media.image || adjusting || cropping || picking) {
        if (fingers) {
          fingers = undefined;
          drag = undefined;
          pressedBlank = false;
          blankStart = undefined;
          view = snapViewToFit(frameFor(media), view, 1.015);
        }
        return;
      }
      const [a, b] = e.touches;
      if (e.cancelable) e.preventDefault();
      const scale = Math.max(1, Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY));
      const point = anchor(node, { x: (a.clientX + b.clientX) / 2, y: (a.clientY + b.clientY) / 2 });
      if (e.type === 'touchstart' || !fingers) {
        pressedBlank = false;
        blankStart = undefined;
        drag = animated = gesture = undefined;
        fingers = { scale, anchor: point, view };
      } else {
        const frame = frameFor(media);
        const zoom = pinchZoom(frame, fingers.view, scale / fingers.scale, fingers.anchor);
        view = panBy(frame, zoom, { x: point.x - fingers.anchor.x, y: point.y - fingers.anchor.y });
      }
    }

    const reset = () => {
      gesture = fingers = undefined;
      touchActive = false;
      touchStartPoint = undefined;
    };
    const touches = ['touchstart', 'touchmove', 'touchend', 'touchcancel'] as const;
    const events = ['gesturestart', 'gesturechange', 'gestureend'];
    node.addEventListener('wheel', wheel, { passive: false });
    for (const type of touches) node.addEventListener(type, touch, { passive: false });
    for (const type of events) window.addEventListener(type, pinch, { capture: true, passive: false });
    window.addEventListener('blur', reset);
    return { destroy() {
      stop();
      if (drag?.media === media) drag = undefined;
      if (cursor?.media === media) cursor = undefined;
      if (animated === media) animated = undefined;
      node.removeEventListener('wheel', wheel);
      for (const type of touches) node.removeEventListener(type, touch);
      for (const type of events) window.removeEventListener(type, pinch, true);
      window.removeEventListener('blur', reset);
    } };
  }

  function start(e: PointerEvent, media: PreviewMedia) {
    pressedBlank = false;
    blankStart = undefined;
    if (!e.isPrimary || e.button || cropping || inspecting || flick || !(e.target instanceof HTMLElement)) return;
    pressedBlank = e.target === e.currentTarget;
    if (pressedBlank) blankStart = { pointer: e.pointerId, x: e.clientX, y: e.clientY };
    if (!view || !media.image || !(e.target instanceof HTMLImageElement || pressedBlank)) return;
    e.target.setPointerCapture(e.pointerId);
    drag = { pointer: e.pointerId, start: { x: e.clientX, y: e.clientY }, media, view };
    animated = undefined;
  }

  function move(e: PointerEvent, media: PreviewMedia) {
    if (blankStart && e.pointerId === blankStart.pointer &&
        Math.hypot(e.clientX - blankStart.x, e.clientY - blankStart.y) > 6) {
      pressedBlank = false;
      blankStart = undefined;
    }
    if (drag && e.pointerId === drag.pointer) {
      const delta = { x: e.clientX - drag.start.x, y: e.clientY - drag.start.y };
      if (Math.hypot(delta.x, delta.y) > 2) {
        pressedBlank = false;
        blankStart = undefined;
      }
      view = panBy(frameFor(drag.media), drag.view, delta);
      cursor = undefined;
    } else if (!e.buttons) {
      cursor = e.target === media.image ? { media, point: { x: e.clientX, y: e.clientY } } : undefined;
    }
  }

  function end(e: PointerEvent) {
    if (drag?.pointer === e.pointerId) drag = undefined;
    if (blankStart?.pointer === e.pointerId) blankStart = undefined;
    if (e.type === 'pointercancel') {
      pressedBlank = false;
      blankStart = undefined;
    }
  }

  function imageDragProps(file: Attachment) {
    const base = attachmentDragProps(file, onDragError, selectedAttachments);
    return {
      ...base,
      onpointerdown: (event: PointerEvent) => {
        if (event.pointerType === 'touch') return;
        base.onpointerdown(event);
      },
      ondragstart: (event: DragEvent) => {
        if (touchActive) {
          event.preventDefault();
          return;
        }
        base.ondragstart(event);
      }
    };
  }

  function sample(media: PreviewMedia, point: Point) {
    const image = media.image;
    if (!image || !media.original) return;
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
    blankStart = undefined;
  }

  function doubleClick(e: MouseEvent & { currentTarget: HTMLElement }, media: PreviewMedia) {
    if (e.target !== media.image || cropping || picking || drag) return;
    animated = primary;
    view = doubleClickZoom(frameFor(media), view, anchor(e.currentTarget, e));
  }
</script>

<svelte:window onblur={() => { drag = undefined; pressedBlank = false; blankStart = undefined; touchActive = false; cursor = undefined; }} />

{#snippet picture(media: PreviewMedia, mirror = false)}
  {@const transform = transformFor(frameFor(media), view)}
  {#each media.layers as layer (layer)}
    {@const visible = layer === media.current}
    {#if !mirror || (visible && flick)}
      <img src={layer.url} alt={mirror || !visible ? '' : media.file.filename} data-image-tier={layer.tier}
        {...mirror || view || picking || cropping || adjusting || flick
          ? { draggable: false } : imageDragProps(media.file)}
        class:mirror class:sharp={transform.scale >= 2 && media.original}
        class:hidden={!mirror && media === primary && flick}
        onload={(e) => { if (!mirror) void ready(media, layer, e.currentTarget); }}
        onerror={() => { if (!mirror) media.decodeError(layer); }}
        style:width={media.size.width + 'px'} style:height={media.size.height + 'px'}
        style:visibility={visible && media.image ? undefined : 'hidden'}
        style:--scale={transform.scale}
        style:transform={`translate3d(calc(-50% + ${transform.x}px), calc(-50% + ${transform.y}px), 0) scale(${transform.scale})`} />
    {/if}
  {/each}
{/snippet}

<div class="panes" data-lightbox-slide class:compare={secondary} class:smooth={animated === primary && !cropping && !inspecting} class:zoomed={view} class:dragging={drag}
  class:inspecting data-backdrop={backdrop}>
  {#each panes as media, i (media)}
    {@const transform = transformFor(frameFor(media), view)}
    {@const showing = secondary && flick ? secondary : media}
    <section data-pane={i ? 'B' : 'A'} aria-label={media.file.filename}>
      {#if secondary}
        <div class="caption">
          <b>{i || flick ? 'B' : 'A'}</b>
          <span title={showing.file.filename}>{showing.file.filename}</span>
          {#if showing.image && showing.dimensionsKnown}
            <small>{showing.size.width} × {showing.size.height}</small>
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
        {#if !i && handoffSrc && !media.image && !media.failed && !secondary && !view}
          <img class="handoff" src={handoffSrc} crossorigin={handoffCors ? 'anonymous' : undefined}
            alt="" aria-hidden="true" draggable="false" />
        {/if}
        {@render picture(media)}
        {#if !i && secondary}{@render picture(secondary, true)}{/if}
        {@render status(showing)}
        {#if !i && cropping && media.original}
          <div class="overlay" style:width={media.size.width * transform.scale + 'px'}
            style:height={media.size.height * transform.scale + 'px'}
            style:transform={`translate(calc(-50% + ${transform.x}px), calc(-50% + ${transform.y}px))`}>
            {@render overlay()}
          </div>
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
  .panes { flex: 1; height: 100%; min-width: 0; display: grid; grid-template-columns: minmax(0, 1fr); user-select: none; overscroll-behavior: none; }
  .compare { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 1px; background: var(--border-subtle); }
  section { display: flex; min-height: 0; flex-direction: column; overscroll-behavior: none; }
  .surface {
    position: relative; flex: 1; overflow: clip; min-height: 0; touch-action: none; overscroll-behavior: none;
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
  img.handoff {
    position: static;
    max-width: 100%;
    max-height: 100%;
    width: auto;
    height: auto;
    object-fit: contain;
    pointer-events: none;
    cursor: default;
  }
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
