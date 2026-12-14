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
  input { width: 68px; cursor: pointer; height: 16px; accent-color: var(--ink-secondary); }
</style>
