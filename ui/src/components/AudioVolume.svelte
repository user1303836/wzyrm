<script lang="ts">
  import { audioEngine } from '../lib/audioEngine';
  import Icon from './Icon.svelte';

  let last = $state(0.75);
  const percent = $derived(Math.round($audioEngine.volume * 100));
</script>

<div class="audio-volume">
  <button type="button" aria-label={percent ? 'Mute preview' : 'Unmute preview'}
    onclick={() => {
      if (percent) last = $audioEngine.volume;
      audioEngine.setVolume(percent ? 0 : last);
    }}>
    <Icon name={percent ? 'volume' : 'volume-off'} size={15} />
  </button>
  <input aria-label="Preview volume" title={'Preview volume ' + percent + '%'} type="range"
    min="0" max="100" value={percent} oninput={e => audioEngine.setVolume(e.currentTarget.valueAsNumber / 100)} />
</div>

<style>
  .audio-volume { display: flex; align-items: center; color: var(--ink-secondary); gap: 4px; }
  button { cursor: pointer; padding: 3px; border-radius: var(--radius-control); }
  button:hover { background: var(--bg-hover); }
  input { width: 68px; cursor: pointer; height: 16px; }
  @media (forced-colors: none) {
    input { appearance: none; }
    input::-webkit-slider-runnable-track { height: 3px; border-radius: 2px; background: var(--ink-muted); }
    input::-moz-range-track { height: 3px; border-radius: 2px; background: var(--ink-muted); }
    input::-webkit-slider-thumb {
      appearance: none; margin-top: -4px; width: 11px; height: 11px; border-radius: 50%;
      background: var(--ink-primary); outline: 1px solid var(--bg-canvas);
    }
    input::-moz-range-thumb {
      border: 0; width: 11px; height: 11px; border-radius: 50%;
      background: var(--ink-primary); outline: 1px solid var(--bg-canvas);
    }
  }
</style>
