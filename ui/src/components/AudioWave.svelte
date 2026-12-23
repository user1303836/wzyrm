<script module lang="ts">
  const waves = new Map<Element, { initial: boolean; draw: (rect: DOMRectReadOnly) => void }>();
  const pending = new Map<Element, DOMRectReadOnly>();
  let observer: ResizeObserver | undefined;
  let settle: number;

  function measure(node: HTMLElement, draw: (rect: DOMRectReadOnly) => void) {
    waves.set(node, { initial: true, draw });
    // The SVG scales during the drag. Re-bin all visible waveforms together at rest.
    observer ??= new ResizeObserver(entries => {
      for (const { target, contentRect } of entries) {
        const wave = waves.get(target);
        if (!wave || !contentRect.width) continue;
        if (wave.initial) {
          wave.initial = false;
          wave.draw(contentRect);
        } else pending.set(target, contentRect);
      }
      if (!pending.size) return;
      clearTimeout(settle);
      settle = window.setTimeout(() => {
        for (const [element, rect] of pending) waves.get(element)?.draw(rect);
        pending.clear();
      }, 100);
    });
    observer.observe(node);
    return {
      destroy() {
        observer?.unobserve(node);
        waves.delete(node);
        pending.delete(node);
        if (!pending.size) clearTimeout(settle);
      }
    };
  }
</script>

<script lang="ts">
  import { devicePixelRatio } from 'svelte/reactivity/window';
  import { audioEngine, audioPosition } from '../lib/audioEngine';
  import { audioWave } from '../lib/audioWave';

  let { peaks, name, duration, active, disabled = false, onSeek }: {
    peaks?: number[];
    name: string;
    duration: number;
    active: boolean;
    disabled?: boolean;
    onSeek: (seconds: number) => void;
  } = $props();

  let hover = $state<number>();
  let box = $state.raw<DOMRectReadOnly>();
  const wave = $derived(audioWave(peaks, box, devicePixelRatio.current ?? 1));
  const progress = $derived(active && duration ? Math.max(0, Math.min(1, $audioPosition / duration)) : 0);
  const path = $derived(box && wave.bars.map(({ peak, left, right }) => {
    const height = Math.round(Math.max(2 * wave.scale, Math.min(1, peak) * wave.height * 15 / 16));
    const top = Math.round((wave.height - height) / 2);
    return `M${left} ${top}H${right}v${height}H${left}Z`;
  }).join(''));
  function ratio(e: PointerEvent) {
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    return Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
  }
</script>

<button type="button" class="audio-wave" use:measure={rect => box = rect} class:active class:playing={active && $audioEngine.playing}
  {disabled} aria-label={'Seek in ' + name}
  onpointerdown={e => {
    if (e.button !== 0) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    hover = ratio(e);
  }}
  onpointermove={e => hover = ratio(e)}
  onpointerup={e => {
    if (!e.currentTarget.hasPointerCapture(e.pointerId)) return;
    onSeek(ratio(e) * duration);
    hover = undefined;
  }}
  onpointerleave={() => hover = undefined} onpointercancel={() => hover = undefined}
  onclick={e => { if (e.detail === 0) onSeek(0); }}
  onkeydown={e => {
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      e.preventDefault();
      onSeek(Math.max(0, Math.min(duration, (progress + (e.key === 'ArrowRight' ? 0.05 : -0.05)) * duration)));
    }
  }}>
  {#if path}
    <svg aria-hidden="true" viewBox={'0 0 ' + wave.width + ' ' + wave.height} preserveAspectRatio="none" shape-rendering="crispEdges">
      <path d={path} fill="currentColor" />
      {#if active}
        <path d={path} fill="var(--progress)" style:clip-path={'inset(0 ' + (1 - progress) * 100 + '% 0 0)'} />
      {/if}
    </svg>
  {:else}
    <span class="baseline">{#if active}<span style:width={progress * 100 + '%'}></span>{/if}</span>
  {/if}
  {#if active}<i style:--position={progress * 100 + '%'}></i>{/if}
  {#if hover !== undefined}<i class="hover" style:--position={hover * 100 + '%'}></i>{/if}
</button>

<style>
  .audio-wave {
    --progress: var(--wave-played);
    width: 100%; min-width: 0; height: 30px; position: relative; cursor: crosshair; touch-action: none;
    color: var(--wzyrm-wave-rest, var(--wave-rest));
  }
  .active.playing { --progress: var(--wave-playing, var(--accent)); }
  svg { display: block; width: 100%; height: 100%; }
  .audio-wave:hover { color: var(--wave-hover, var(--ink-muted)); }
  i, .baseline { position: absolute; top: 0; bottom: 0; width: 1px; background: var(--progress); }
  i { left: min(var(--position), 100% - 1px); pointer-events: none; }
  i.hover { background: var(--wave-cursor, var(--ink-primary)); }
  .baseline { inset: 50% 0 auto; width: auto; background: var(--wave-baseline, var(--border-strong)); height: 1px; }
  .baseline span { display: block; height: 100%; background: var(--progress); }
</style>
