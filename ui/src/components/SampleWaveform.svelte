<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import { devicePixelRatio } from 'svelte/reactivity/window';
  import { compilePatch, limit, type SamplerPatch, type SampleSource } from '../lib/sampler/types';
  import { nearestZero, type Pyramid, type RenderedWave } from '../lib/sampler/waveformData';
  import { drawWaveform, visibleSamples, waveformPalette, waveLayout, waveNodes, zoomView, type Handle, type WaveView } from '../lib/sampler/waveformRenderer';
  import Icon from './Icon.svelte';

  let { source, pyramid, rendered, patch, meter, onPatch, onSeek }: {
    source: SampleSource;
    pyramid: Pyramid;
    rendered?: RenderedWave;
    patch: SamplerPatch;
    meter: Float64Array;
    onPatch: (patch: SamplerPatch) => void;
    onSeek: (offsetSec: number) => void;
  } = $props();
  const frames = $derived(source.left.length);
  const rate = $derived(source.sampleRate);
  const p = $derived(compilePatch(patch, frames, rate));
  let canvas: HTMLCanvasElement;
  let width = $state(0), height = $state(0);
  let view = $state.raw<WaveView>(untrack(() => ({ from: 0, span: frames })));
  let showAdsr = $state(true);
  let snap = $state(false);
  let theme = $state(0);
  const g = $derived(waveLayout(width, height, view, p));
  const nodes = $derived(waveNodes(g, p, showAdsr));
  const playhead = $derived(g.x(meter[1] * rate));
  const scale = $derived(devicePixelRatio.current ?? 1);
  const core = $derived(Math.max(1, Math.round(1.5 * scale)));
  let drag: { id: Handle; x: number; y: number; initial: SamplerPatch } | undefined;
  let pan: { x: number; view: WaveView; moved: boolean } | undefined;
  const fingers = new Map<number, number>();
  let distance = 0;

  const palette = $derived.by(() => {
    void theme;
    void scale;
    return width && height ? waveformPalette(canvas) : undefined;
  });

  $effect(() => {
    const colors = palette;
    if (!colors) return;
    const layout = g, data = pyramid, audio = source, settings = p, envelope = showAdsr;
    const output = rendered;
    let cancelled = false;
    const frame = requestAnimationFrame(async () => {
      const samples = await visibleSamples(layout, output);
      if (!cancelled) drawWaveform(canvas, colors, audio, data, layout, settings, envelope, output, samples);
    });
    return () => {
      cancelled = true;
      cancelAnimationFrame(frame);
    };
  });

  function zoom(factor: number, anchor = 0.5, pan = 0) {
    view = zoomView(view, frames, factor, anchor, pan);
  }

  export function fit() {
    view = { from: 0, span: frames };
  }

  function anchor(clientX: number) {
    return limit((clientX - canvas.getBoundingClientRect().left - g.left) / (g.right - g.left), 0, 1);
  }

  onMount(() => {
    const themeChanged = () => theme++;
    function wheel(e: WheelEvent) {
      e.preventDefault();
      const dy = e.deltaY * (e.deltaMode === 1 ? 16 : 1);
      if (e.shiftKey || Math.abs(e.deltaX) > Math.abs(dy)) zoom(1, 0, (e.deltaX || dy) / g.pixels);
      else zoom(Math.exp(limit(dy * (e.ctrlKey ? 0.022 : 0.004), -1, 1)), anchor(e.clientX));
    }
    canvas.addEventListener('wheel', wheel, { passive: false });
    window.addEventListener('wzyrm-theme-changed', themeChanged);
    window.addEventListener('resize', themeChanged);
    document.fonts?.addEventListener('loadingdone', themeChanged);
    const observer = new MutationObserver(themeChanged);
    observer.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme', 'data-custom-theme'] });
    return () => {
      observer.disconnect();
      canvas.removeEventListener('wheel', wheel);
      window.removeEventListener('wzyrm-theme-changed', themeChanged);
      window.removeEventListener('resize', themeChanged);
      document.fonts?.removeEventListener('loadingdone', themeChanged);
    };
  });

  function pointerDown(e: PointerEvent) {
    if (e.button !== 0) return;
    canvas.setPointerCapture(e.pointerId);
    fingers.set(e.pointerId, e.clientX);
    if (fingers.size === 1) pan = { x: e.clientX, view, moved: false };
    else {
      pan = undefined;
      const [a, b] = fingers.values();
      distance = Math.abs(a - b);
    }
  }

  function pointerMove(e: PointerEvent) {
    if (!fingers.has(e.pointerId)) return;
    fingers.set(e.pointerId, e.clientX);
    if (fingers.size === 2) {
      const [a, b] = fingers.values(), next = Math.abs(a - b);
      if (next && distance) zoom(distance / next, anchor((a + b) / 2));
      distance = next;
    } else if (pan && Math.abs(e.clientX - pan.x) > 2) {
      pan.moved = true;
      view = zoomView(pan.view, frames, 1, 0, (pan.x - e.clientX) / g.pixels);
    }
  }

  function pointerUp(e: PointerEvent) {
    if (pan && !pan.moved && e.type === 'pointerup') {
      onSeek(limit(g.time(e.clientX - canvas.getBoundingClientRect().left), 0, p.duration - 1 / rate));
    }
    fingers.delete(e.pointerId);
    pan = undefined;
  }

  function adjust(id: Handle, initial: SamplerPatch, dx: number, dy: number, fine: boolean, reset = false) {
    const a = initial.adsr;
    const settings = compilePatch(initial, frames, rate);
    const delta = fine ? Math.round(dx) : dx / g.pixels;
    const dt = delta * settings.stretchRatio / rate;
    const edge = (frame: number) => snap && !fine ? nearestZero(source, frame) : frame;
    if (id === 'start') {
      const frame = reset ? 0 : limit(edge(Math.round(settings.start + delta)), 0, settings.end - 1);
      onPatch({ ...initial, startSec: frame / rate });
    } else if (id === 'end') {
      const frame = reset ? frames : limit(edge(Math.round(settings.end + delta)), settings.start + 1, frames);
      onPatch({ ...initial, endSec: frame / rate });
    } else if (id === 'fadeIn') {
      onPatch({ ...initial, fadeInSec: reset ? 0 : initial.fadeInSec + dt });
    } else if (id === 'fadeOut') {
      onPatch({ ...initial, fadeOutSec: reset ? 0 : initial.fadeOutSec - dt });
    } else if (id === 'attack') {
      const max = settings.duration - a.decaySec - a.releaseSec;
      onPatch({ ...initial, adsr: { ...a, attackSec: reset ? 0 : limit(a.attackSec + dt, 0, max) } });
    } else if (id === 'decay' || id === 'sustain') {
      const max = settings.duration - a.attackSec - a.releaseSec;
      const decaySec = id === 'sustain' ? a.decaySec : reset ? 0 : limit(a.decaySec + dt, 0, max);
      const sustain = reset && id === 'sustain' ? 1 : limit(a.sustain - dy / (g.bottom - g.top) * (fine ? 0.1 : 1), 0, 1);
      onPatch({ ...initial, adsr: { ...a, decaySec, sustain } });
    } else if (id === 'release') {
      onPatch({ ...initial, adsr: { ...a, releaseSec: reset ? 0 : a.releaseSec - dt } });
    } else {
      const delta = (id === 'attackCurve' ? -dy : dy) / (fine ? 500 : 74);
      onPatch({ ...initial, adsr: { ...a, [id]: reset ? 0 : limit(a[id] + delta, -1, 1) } });
    }
  }

  function begin(e: PointerEvent, id: Handle) {
    if (e.button !== 0) return;
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    drag = { id, x: e.clientX, y: e.clientY, initial: patch };
  }

  function move(e: PointerEvent) {
    if (drag && (e.currentTarget as HTMLElement).hasPointerCapture(e.pointerId)) {
      adjust(drag.id, drag.initial, e.clientX - drag.x, e.clientY - drag.y, e.shiftKey);
    }
  }

  function key(e: KeyboardEvent, id: Handle) {
    if (!e.key.startsWith('Arrow')) return;
    e.preventDefault();
    const dx = e.key === 'ArrowLeft' ? -1 : e.key === 'ArrowRight' ? 1 : 0;
    const dy = e.key === 'ArrowUp' ? -1 : e.key === 'ArrowDown' ? 1 : 0;
    adjust(id, patch, dx, dy * 4, e.shiftKey);
  }

  function meterHeight(value: number) {
    return limit(1 + 20 * Math.log10(value) / 54, 0, 1) * 100 + '%';
  }
</script>

<div class="wave-tools">
  <button type="button" class="header-button" class:active={showAdsr} aria-pressed={showAdsr}
    onclick={() => showAdsr = !showAdsr}><Icon name="sliders" size={13} />Envelope</button>
  <button type="button" class="header-button" class:active={snap} aria-pressed={snap}
    onclick={() => snap = !snap}>Snap to zero</button>
  <div class="zoom">
    <button type="button" class="header-button" aria-label="Zoom out" disabled={view.span >= frames} onclick={() => zoom(2)}>
      <Icon name="zoom-out" size={15} />
    </button>
    <button type="button" class="header-button" aria-label="Fit sample" title="Show complete sample" onclick={fit}>
      {(frames / view.span).toFixed(view.span === frames ? 0 : 1)}×
    </button>
    <button type="button" class="header-button" aria-label="Zoom in" disabled={view.span <= 12} onclick={() => zoom(0.5)}>
      <Icon name="zoom-in" size={15} />
    </button>
  </div>
</div>
<div class="stage">
  <div class="plot" bind:clientWidth={width} bind:clientHeight={height}>
    <canvas bind:this={canvas} aria-label="Sample waveform" data-sample-waveform
      onpointerdown={pointerDown} onpointermove={pointerMove} onpointerup={pointerUp} onpointercancel={pointerUp}>
    </canvas>
    {#if meter[0] && playhead >= g.left && playhead <= g.right}
      <div class="playhead" style:left={Math.round(playhead * scale - core / 2) / scale + 'px'}
        style:width={core / scale + 'px'}></div>
    {/if}
    {#each nodes as node (node.id)}
      {@const flag = node.id === 'start' || node.id === 'end'}
      <button type="button" class="handle" data-handle={node.id} class:flag class:end={node.id === 'end'}
        class:curve={node.id.endsWith('Curve')} class:fade={node.id.startsWith('fade')}
        class:decay={node.id === 'decay'} style:left={node.x + 'px'} style:top={node.y + 'px'}
        aria-label={node.label + ' handle'} title={node.label + ' · Double-click to reset'}
        onpointerdown={e => begin(e, node.id)} onpointermove={move} onpointercancel={() => drag = undefined}
        onpointerup={() => drag = undefined} onkeydown={e => key(e, node.id)}
        ondblclick={() => adjust(node.id, patch, 0, 0, false, true)}>
        {#if flag}{node.label}{/if}
      </button>
    {/each}
  </div>
  <div class="meters" aria-label="Stereo levels" title="Stereo peak and RMS">
    {#each [0, 1] as ch}
      <div class="track">
        <div class="peak" class:clip={meter[2 + ch] > 1} style:height={meterHeight(meter[2 + ch])}></div>
        <div class="rms" style:height={meterHeight(meter[4 + ch])}></div>
        <span>{ch ? 'R' : 'L'}</span>
      </div>
    {/each}
  </div>
</div>

<style>
  .wave-tools, .zoom, .stage, .meters { display: flex; align-items: center; }
  .wave-tools { gap: 5px; padding: 6px 16px; border-top: 1px solid var(--border-hairline); }
  .wave-tools button { height: 25px; font-size: 11.5px; }
  .zoom { margin-left: auto; font-variant-numeric: tabular-nums; }
  .zoom button { font-family: var(--font-mono); font-size: 11px; }
  button:disabled { opacity: 0.45; cursor: default; }
  .stage { align-items: stretch; border-block: 1px solid var(--border-subtle); background: var(--bg-sidebar); flex: none; }
  .plot { position: relative; flex: 1; min-width: 0; height: clamp(230px, 34dvh, 408px); overflow: hidden; user-select: none; }
  canvas {
    color: var(--wzyrm-wave-rest, var(--wave-rest));
    display: block; width: 100%; height: 100%; touch-action: none; cursor: crosshair;
  }
  canvas:active { cursor: grabbing; }
  .playhead {
    pointer-events: none; position: absolute; top: 21px; bottom: 0; background: var(--wave-playing, var(--accent));
  }
  .playhead::before {
    position: absolute; content: ''; right: calc(100% + 1px); width: 11px; top: 0; bottom: 0;
    background: var(--accent-soft); border-right: 4px solid var(--accent-border);
  }
  .playhead::after { position: absolute; content: ''; right: 100%; width: 1px; top: 0; bottom: 0; background: var(--bg-canvas); }
  .handle {
    position: absolute; width: 16px; height: 16px; transform: translate(-50%, -50%); cursor: ew-resize;
    touch-action: none; display: grid; place-items: center; border-radius: 50%;
  }
  .handle:not(.flag)::after {
    content: ''; width: 10px; height: 10px; border-radius: 50%;
    background: var(--bg-canvas); border: 2px solid var(--accent); outline: 1px solid var(--bg-canvas);
  }
  .handle:not(.flag):is(:hover,:active)::after { background: var(--accent); border-color: var(--bg-canvas); outline-color: var(--accent); }
  .handle.decay { cursor: move; }
  .handle.curve, .handle[data-handle="sustain"] { cursor: ns-resize; }
  .handle.curve::after { width: 7px; height: 7px; border-radius: 1px; transform: rotate(45deg); background: var(--accent); }
  .handle.fade::after { border-color: var(--ink-secondary); border-radius: 2px; width: 9px; height: 9px; }
  .handle.flag {
    transform: translateY(-50%); background: var(--accent); color: var(--accent-fg); font-weight: 500;
    width: auto; height: 17px; border-radius: 1px 4px 4px 1px; padding: 0 6px; font-size: 10.5px; z-index: 1;
  }
  .handle.flag.end { transform: translate(-100%, -50%); border-radius: 4px 1px 1px 4px; }
  .meters { padding: 23px 10px 24px; gap: 5px; align-items: stretch; border-left: 1px solid var(--border-subtle); }
  .track { position: relative; width: 6px; background: var(--border-subtle); }
  .peak, .rms { position: absolute; left: 0; width: 100%; bottom: 0; background: var(--ink-faint); }
  .rms { background: var(--ink-primary); }
  .peak::after {
    content: ''; position: absolute; inset: 0 0 auto; height: min(1px, 100%); z-index: 1;
    pointer-events: none; background: var(--ink-primary);
  }
  .peak.clip::after { height: 4px; background: var(--wave-clip, var(--status-danger)); }
  .track span {
    position: absolute; top: calc(100% + 6px); left: 50%; transform: translateX(-50%);
    color: var(--ink-muted); font: 10px var(--font-mono);
  }
  @media (max-width: 720px) {
    .wave-tools { padding-inline: 6px; gap: 0; }
    .meters { padding-inline: 6px; }
  }
  @media (max-height: 730px) { .plot { height: 218px; } }
</style>
