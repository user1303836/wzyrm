<script lang="ts">
  import { controlValue, parameterWheel } from '../lib/sampler/control';

  let { label, value, defaultValue, unit = '', min = 0, max, step, wheelStep, reference = 0, precision = 0, disabled = false, onChange }: {
    label: string;
    value: number;
    defaultValue?: number;
    unit?: string;
    min?: number;
    max: number;
    step: number;
    wheelStep?: number;
    reference?: number;
    precision?: number;
    disabled?: boolean;
    onChange: (value: number) => void;
  } = $props();
  let editing = $state(false);
  let text = $state('');
  const display = $derived(value.toFixed(precision));
  const pos = $derived(100 * (value - min) / Math.max(1e-12, max - min));
  let input: HTMLInputElement;

  function change(n: number) {
    const next = controlValue(n, min, max, step);
    if (!disabled && next !== undefined && next !== value) onChange(next);
  }

  function reset(e: MouseEvent) {
    if (disabled || e.target === input) return;
    const next = controlValue(defaultValue, min, max);
    if (next === undefined) return;
    e.preventDefault();
    input.blur();
    if (next !== value) onChange(next);
  }

  function wheel(node: HTMLElement) {
    const amount = parameterWheel();
    function adjust(e: WheelEvent) {
      if (disabled || (!e.deltaY && !(e.shiftKey && e.deltaX))) return;
      e.preventDefault();
      if (editing || max <= min) return;
      const delta = amount(e, step, wheelStep);
      if (delta) change(value + delta);
    }
    node.addEventListener('wheel', adjust, { passive: false });
    return { destroy: () => node.removeEventListener('wheel', adjust) };
  }
</script>

<div class="control" role="group" class:disabled use:wheel ondblclick={reset}>
  <label>
    <span>{label}</span>
    <span class="readout">
      <input bind:this={input} type="number" aria-label={label} {disabled} {min} {max} {step}
        value={editing ? text : display} style:width={Math.max(3, (editing ? text : display).length + 0.6) + 'ch'}
        onfocus={e => {
          text = display;
          editing = true;
          e.currentTarget.select();
        }}
        oninput={e => text = e.currentTarget.value}
        onchange={e => change(e.currentTarget.valueAsNumber)}
        onkeydown={e => {
          if (e.key === 'Enter') { e.preventDefault(); e.currentTarget.blur(); }
          if (e.key === 'Escape') {
            e.preventDefault();
            e.currentTarget.value = display;
            e.currentTarget.blur();
          }
        }}
        onblur={() => editing = false} />{unit}
    </span>
  </label>
  <div class="slider">
    <span style:width={pos + '%'}></span>
    {#if min < reference && reference < max}
      <i aria-hidden="true" style:--fraction={(reference - min) / (max - min)}></i>
    {/if}
    <input aria-label={label + ' slider'} type="range" {min} {max} {step} value={value} disabled={disabled || max <= min}
      oninput={e => change(e.currentTarget.valueAsNumber)} />
  </div>
</div>

<style>
  .control { min-width: 0; display: flex; flex-direction: column; justify-content: space-between; container-type: inline-size; }
  label { display: flex; align-items: baseline; justify-content: space-between; gap: 3px; flex-wrap: wrap; font-size: 11.5px; color: var(--ink-secondary); }
  .readout { white-space: nowrap; display: flex; align-items: baseline; font: 10.5px var(--font-mono); gap: 1px; color: var(--ink-muted); }
  input[type=number] {
    font: 11.5px var(--font-mono); appearance: textfield; color: var(--ink-primary); text-align: right;
    max-width: 11ch; height: 17px; border-radius: 3px; font-variant-numeric: tabular-nums;
  }
  input::-webkit-inner-spin-button, input::-webkit-outer-spin-button { appearance: none; margin: 0; }
  input[type=number]:focus { background: var(--accent-soft); outline: 1px solid var(--accent); }
  .slider { --thumb: 9px; height: 16px; position: relative; }
  .slider::before, .slider span { position: absolute; content: ''; top: 7px; height: 2px; background: var(--border-strong); left: 0; right: 0; }
  .slider span { background: var(--ink-muted); }
  .slider i {
    position: absolute; top: 5px; width: 1px; height: 6px; background: var(--ink-muted); pointer-events: none;
    left: calc(var(--thumb) / 2 + var(--fraction) * (100% - var(--thumb)) - 0.5px);
  }
  input[type=range] { position: absolute; width: 100%; height: 16px; border: 0; background: transparent; appearance: none; cursor: ew-resize; }
  input[type=range]::-webkit-slider-thumb { appearance: none; width: var(--thumb); height: var(--thumb); border-radius: 100%; background: var(--ink-primary); }
  input[type=range]::-moz-range-thumb { width: var(--thumb); height: var(--thumb); border: 0; border-radius: 100%; background: var(--ink-primary); }
  .slider:focus-within span, .slider:active span { background: var(--accent); }
  .disabled, .disabled input { color: var(--ink-muted); }
  .disabled .slider { opacity: 0.42; }
  input:disabled { cursor: default; }
  @container (max-width: 108px) {
    label { flex-direction: column; gap: 0; align-items: start; }
  }
</style>
