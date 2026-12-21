<script lang="ts">
  import { isCompositionKey } from '../lib/hotkeys';
  import { controlPosition, controlValue, dragPosition, parameterWheel, positionValue, type ControlScale } from '../lib/sampler/control';
  import { curvePoints } from '../lib/sampler/controlGraphics';
  import { envelope } from '../lib/sampler/dsp/envelope';
  import SampleDial from './SampleDial.svelte';

  let { label, value, defaultValue, unit = '', min = 0, max, step, wheelStep = step, dragStep = step, precision = 0, disabled = false,
    kind = 'dial', scale = 'linear', onChange }: {
    label: string;
    value: number;
    defaultValue: number;
    unit?: string;
    min?: number;
    max: number;
    step: number;
    wheelStep?: number;
    dragStep?: number;
    precision?: number;
    disabled?: boolean;
    kind?: 'dial' | 'compact' | 'fader' | 'start' | 'end' | 'fadeIn' | 'fadeOut' | 'rise' | 'fall';
    scale?: ControlScale;
    onChange: (value: number) => void;
  } = $props();

  const position = $derived(controlPosition(value, min, max, scale));
  const centered = $derived(scale === 'bipolar' || scale === 'ratio');
  const curve = $derived(kind === 'rise' || kind === 'fall');
  const register = $derived(kind === 'start' || kind === 'end' || kind === 'fadeIn' || kind === 'fadeOut');
  const locked = $derived(disabled || max <= min);
  const inputStep = $derived(scale === 'ratio' ? 0.001 : step);
  const display = $derived(scale === 'ratio' ? String(+value.toFixed(3)) : value.toFixed(precision));
  let editing = $state(false);
  let dragging = $state(false);
  let text = $state('');
  let slider: HTMLDivElement;
  let input: HTMLInputElement;
  let drag: { id: number; y: number; position: number; fine: boolean; readout: boolean } | undefined;

  function change(n: number, increment: number | 'exact' = inputStep) {
    const next = controlValue(n, min, max, increment === 'exact' ? undefined : increment);
    if (!locked && next !== undefined && next !== value) onChange(next);
  }

  function reset(e: MouseEvent) {
    if (locked) return;
    e.preventDefault();
    editing = false;
    input.blur();
    change(defaultValue, 'exact');
  }

  function begin(e: PointerEvent) {
    if (locked || drag || !e.isPrimary || e.button !== 0 || (editing && e.target === input)) return;
    e.preventDefault();
    const readout = e.target instanceof Element && !!e.target.closest('.readout');
    if (!readout) slider.focus({ preventScroll: true });
    (readout ? input : slider).setPointerCapture(e.pointerId);
    drag = { id: e.pointerId, y: e.clientY, position, readout, fine: e.shiftKey };
  }

  function move(e: PointerEvent) {
    if (!drag || e.pointerId !== drag.id) return;
    const dy = e.clientY - drag.y;
    if (!dragging && Math.abs(dy) < 2) return;
    dragging = true;
    drag.y = e.clientY;
    if (drag.fine !== e.shiftKey) drag.position = position;
    drag.fine = e.shiftKey;
    drag.position = dragPosition(drag.position, dy, drag.fine);
    change(positionValue(drag.position, min, max, scale), drag.fine ? step : dragStep);
  }

  function end(e: PointerEvent) {
    if (e.pointerId !== drag?.id) return;
    if (e.type === 'pointerup' && !dragging && drag.readout) {
      input.focus({ preventScroll: true });
      input.select();
    }
    dragging = false;
    drag = undefined;
  }

  function keydown(e: KeyboardEvent) {
    if (locked || e.altKey || e.metaKey || e.ctrlKey) return;
    const amount = e.shiftKey ? step : wheelStep;
    const page = Math.max(amount, (max - min) / 10);
    switch (e.key) {
      case 'ArrowRight': case 'ArrowUp': change(value + amount); break;
      case 'ArrowLeft': case 'ArrowDown': change(value - amount); break;
      case 'PageUp': change(value + page); break;
      case 'PageDown': change(value - page); break;
      case 'Home': change(min, 'exact'); break;
      case 'End': change(max, 'exact'); break;
      default: return;
    }
    e.preventDefault();
    e.stopPropagation();
  }

  function typeKey(e: KeyboardEvent) {
    e.stopPropagation();
    if (isCompositionKey(e) || (e.key !== 'Enter' && e.key !== 'Escape')) return;
    e.preventDefault();
    if (e.key === 'Escape') editing = false;
    slider.focus({ preventScroll: true });
  }

  function wheel(node: HTMLElement) {
    const amount = parameterWheel();
    function adjust(e: WheelEvent) {
      if (disabled || (!e.deltaY && !(e.shiftKey && e.deltaX))) return;
      e.preventDefault();
      if (editing || locked) return;
      const delta = amount(e, step, wheelStep);
      if (delta) change(value + delta);
    }
    node.addEventListener('wheel', adjust, { passive: false });
    return { destroy: () => node.removeEventListener('wheel', adjust) };
  }
</script>

<div role="group" class="control" class:register class:compact={kind === 'compact'} class:curve
  class:locked class:dragging use:wheel ondblclick={reset}
  onpointerdown={begin} onpointermove={move} onpointerup={end} onpointercancel={end} onlostpointercapture={end}>
  {#if !curve}<span class="name">{label}</span>{/if}
  <div class="surface" bind:this={slider} role="slider" tabindex={locked ? -1 : 0} aria-label={label + ' slider'}
    aria-orientation="vertical" aria-valuenow={value} aria-valuemin={min} aria-valuemax={max}
    aria-valuetext={(display + ' ' + unit).trim()} aria-disabled={locked} onkeydown={keydown}
    title={label + ' · Drag or scroll, Shift for fine control, double-click to reset'}>
    {#if kind === 'dial' || kind === 'compact'}
      <SampleDial {position} {centered} {locked} detent={controlPosition(defaultValue, min, max, scale)} />
    {:else if kind === 'fader'}
      <svg class="fader" viewBox="0 0 40 54" aria-hidden="true" fill="none">
        {#each [5, 16, 27, 38, 49] as y}
          <path d={`M${y === 27 ? 6 : 9} ${y} H13 M27 ${y} H${y === 27 ? 34 : 31}`} stroke="var(--border-strong)" />
        {/each}
        <path d="M20 5 V49" stroke="var(--sample-track)" stroke-width="1.5" />
        <path d={'M20 49 v' + -44 * position} stroke="var(--accent)" stroke-width="3" />
        <rect x="12" y={46 - 44 * position} width="16" height="6" rx="1.5" fill="currentColor" />
      </svg>
    {:else if curve}
      {@const rise = kind === 'rise'}
      <svg viewBox="0 0 38 24" class="bend" aria-hidden="true" fill="none">
        <path d={rise ? 'M3 20 L35 4' : 'M3 4 L35 20'} stroke="var(--border-strong)" stroke-dasharray="2 2" />
        <polyline points={curvePoints(value, 3, rise ? 20 : 4, 32, rise ? 16 : -16)} stroke="currentColor"
          stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
        <path d="M0 -3 L3 0 0 3 -3 0Z" fill="var(--accent)"
          transform={'translate(19 ' + (rise ? 20 - 16 * envelope.curve(0.5, value) : 4 + 16 * envelope.curve(0.5, value)) + ')'} />
      </svg>
    {:else}
      <svg class="trim" viewBox="0 0 32 28" aria-hidden="true" fill="none" stroke-width="1.5" stroke-linejoin="round">
        {#if kind === 'start' || kind === 'end'}
          {@const x = (kind === 'start' ? 3 : 9) + 20 * position}
          <path d="M2 14 H30" stroke="var(--border-strong)" />
          <path d="M3 11 V17 M9 12 V16 M16 11 V17 M23 12 V16 M29 11 V17" stroke="var(--border-strong)" stroke-width="1" />
          <path d={'M' + x + ' 14 H' + (kind === 'start' ? 30 : 2)} stroke="currentColor" />
          <path d={'M' + x + ' 25 V3 h' + (kind === 'start' ? 6 : -6) + ' v5 h' + (kind === 'start' ? -6 : 6)}
            stroke="var(--accent)" fill="var(--accent)" />
        {:else}
          {@const x = 3 + 26 * position}
          <g transform={kind === 'fadeOut' ? 'translate(32 0) scale(-1 1)' : undefined}>
            <path d="M3 5 V23 H29" stroke="var(--border-strong)" />
            <path d={'M3 23 L' + x + ' 5 H29 V23Z'} fill="var(--accent-soft)" />
            <path d={'M3 23 L' + x + ' 5 H29'} stroke="currentColor" />
            <rect x={x - 2.5} y="2.5" width="5" height="5" rx="1" fill="var(--accent)" />
          </g>
        {/if}
      </svg>
    {/if}
  </div>
  <span class="readout">
    {#if scale === 'bipolar' && value > 0 && !editing}<span>+</span>{/if}
    <input bind:this={input} type="number" aria-label={label} disabled={locked} {min} {max} step={inputStep}
      value={editing ? text : display} style:width={Math.max(editing ? 4 : 1, (editing ? text : display).length) + 0.4 + 'ch'}
      onfocus={() => { text = display; editing = true; input.select(); }}
      oninput={() => text = input.value}
      onkeydown={typeKey} onkeyup={e => e.stopPropagation()}
      onblur={() => {
        if (editing && text !== display) change(input.valueAsNumber);
        editing = false;
      }} />
    {#if unit}<span class="unit">{unit}</span>{/if}
  </span>
</div>

<style>
  .control {
    display: grid; align-content: center; justify-items: center; min-width: 0; gap: 2px;
    user-select: none; touch-action: none; cursor: ns-resize; color: var(--ink-primary);
  }
  .surface { display: grid; place-items: center; width: min(100%, 72px); border-radius: var(--radius-control); }
  .name { font-size: 11.5px; line-height: 16px; font-weight: 500; color: var(--ink-secondary); white-space: nowrap; }
  .fader { width: 40px; margin-block: 2px; }
  .readout {
    position: relative; display: flex; align-items: baseline; max-width: 100%; min-width: 0;
    font: 12px/20px var(--font-mono); font-variant-numeric: tabular-nums;
  }
  .unit { color: var(--ink-secondary); font-size: 11px; margin-left: 1px; }
  input {
    appearance: textfield; text-align: center; font: inherit; font-variant-numeric: tabular-nums;
    min-width: 0; height: 20px; border-radius: 3px; cursor: inherit;
  }
  input::-webkit-inner-spin-button, input::-webkit-outer-spin-button { appearance: none; margin: 0; }
  input:focus { background: var(--accent-soft); cursor: text; }
  .control:not(.locked):is(:hover, :focus-within, .dragging) .name { color: var(--ink-primary); }
  .control:not(.locked):is(:hover, .dragging) .readout { color: var(--accent); }
  .locked { cursor: default; color: var(--ink-muted); }
  .compact, .register { grid-template-columns: auto minmax(0, 1fr); grid-template-rows: 1fr 1fr; gap: 0 10px; justify-items: start; }
  .compact .surface { grid-area: 1 / 1 / 3 / 2; width: 54px; }
  .register .surface { grid-area: 1 / 1 / 3 / 2; width: 32px; }
  .compact .name, .register .name { grid-area: 1 / 2; align-self: end; }
  .compact .readout, .register .readout { grid-area: 2 / 2; align-self: start; margin-left: -0.2ch; font-size: 13px; }
  .trim { width: 100%; }
  .curve { display: flex; gap: 5px; align-items: center; justify-content: center; }
  .curve .surface { width: 38px; flex: none; }
  .curve .readout { color: var(--ink-secondary); font-size: 11px; }
  .bend { width: 100%; }
  @media (max-width: 1050px) {
    .compact, .register { column-gap: 7px; }
    .compact .surface { width: 48px; }
    .register .surface { width: 28px; }
    .compact .readout, .register .readout { font-size: 12px; }
  }
  @media (max-width: 400px) {
    .curve { gap: 2px; }
    .curve .surface { width: 31px; }
  }
  @media (max-width: 360px) {
    .curve { flex-direction: column; }
    .compact .surface { width: 40px; }
    .compact { column-gap: 4px; }
  }
</style>
