<script lang="ts">
  import { audioPosition } from '../lib/audioEngine';

  let { peaks, name, duration, active, disabled = false, onSeek }: {
    peaks?: number[];
    name: string;
    duration: number;
    active: boolean;
    disabled?: boolean;
    onSeek: (seconds: number) => void;
  } = $props();

  let hover = $state<number>();
  const progress = $derived(active && duration ? Math.max(0, Math.min(1, $audioPosition / duration)) : 0);
  const path = $derived(peaks?.map((v, i) => {
    const height = Math.round(Math.max(0.05, v) * 15);
    return 'M' + (3 * i + 1.5) + ' ' + (16 - height) + 'v' + height * 2;
  }).join('') || '');
  function ratio(e: PointerEvent) {
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    return Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
  }
</script>

<button type="button" class="audio-wave" class:active {disabled} aria-label={'Seek in ' + name}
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
    <svg aria-hidden="true" viewBox={'0 0 ' + (peaks?.length ?? 0) * 3 + ' 32'} preserveAspectRatio="none">
      <path d={path} stroke="currentColor" stroke-width="2" />
      {#if active}
        <path d={path} stroke="var(--accent)" stroke-width="2" style:clip-path={'inset(0 ' + (1 - progress) * 100 + '% 0 0)'} />
      {/if}
    </svg>
  {:else}
    <span class="baseline"></span>
  {/if}
  {#if active}<i style:left={progress * 100 + '%'}></i>{/if}
  {#if hover !== undefined}<i class="hover" style:left={hover * 100 + '%'}></i>{/if}
</button>

<style>
  .audio-wave { width: 100%; min-width: 0; height: 30px; position: relative; color: var(--ink-faint); cursor: crosshair; touch-action: none; }
  svg { width: 100%; height: 100%; }
  .audio-wave:hover, .active { color: var(--ink-muted); }
  i, .baseline { position: absolute; top: 0; bottom: 0; width: 1px; background: var(--accent); }
  i.hover { background: var(--ink-primary); }
  .baseline { inset: 50% 0 auto; width: auto; background: var(--border-strong); height: 1px; }
</style>
