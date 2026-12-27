<script lang="ts">
  import { onMount } from 'svelte';
  import { getDownloadUrl, resolveAssetUrl } from '../lib/api';
  import { audioEngine, audioPosition, sampleEditor } from '../lib/audioEngine';
  import { formatDurationPrecise } from '../lib/format';
  import { channelLabel } from '../lib/channels';
  import { recordFiles } from '../lib/usage';
  import type { Item } from '../lib/types';
  import AudioWave from './AudioWave.svelte';
  import AudioVolume from './AudioVolume.svelte';
  import Icon from './Icon.svelte';

  let { hidden, onJump }: { hidden: boolean; onJump: (item: Item) => void } = $props();
  const current = $derived($audioEngine.current);
  onMount(audioEngine.mount);
</script>

{#if current && !hidden}
  {@const file = current.file}
  <section data-wzyrm-part="audio-dock" aria-label="Audio preview" class="dock">
    <button class="play" type="button" aria-label={$audioEngine.playing ? 'Pause preview' : 'Play preview'}
      onclick={() => audioEngine.toggle()}>
      <Icon name={$audioEngine.playing ? 'pause' : 'play'} size={14} />
    </button>
    <button class="source" type="button" title="Jump to source" onclick={() => onJump(current.item)}>
      <span>{file.filename}</span>
      <small>{channelLabel(current.item.channel_slug)}{#if $audioEngine.region} · {$audioEngine.region.name}{/if}</small>
    </button>
    {#if $audioEngine.error}
      <div class="error">
        <span role="alert">{$audioEngine.error}</span>
        {#if $audioEngine.errorRetryable}
          <button type="button" class="header-button" onclick={() => audioEngine.toggle()}>Retry</button>
        {/if}
        {#if $audioEngine.errorKind === 'unsupported' && !file.source_offline && file.content_url}
          <a class="header-button" href={resolveAssetUrl(file.content_url)} target="_blank" rel="noopener noreferrer">Open original</a>
          <a class="header-button" href={getDownloadUrl(file.content_url)} download={file.filename}
            onclick={() => recordFiles('download', [file])}>Download</a>
        {/if}
      </div>
    {:else}
      <div class="wave">
        <AudioWave peaks={file.waveform} name={file.filename} duration={$audioEngine.duration} active
          onSeek={seconds => void audioEngine.play(current, seconds)} />
      </div>
      <span class="times">{formatDurationPrecise($audioPosition * 1000)} / {formatDurationPrecise($audioEngine.duration * 1000)}</span>
    {/if}
    <button class="header-button" class:active={$audioEngine.loop} aria-pressed={$audioEngine.loop}
      type="button" aria-label="Loop preview" title="Loop preview" onclick={() => audioEngine.setOption('loop')}>
      <Icon name="repeat" size={16} />
    </button>
    <div class="volume"><AudioVolume /></div>
    <button class="header-button jump" type="button" title="Jump to source" aria-label="Jump to source" onclick={() => onJump(current.item)}>
      <Icon name="external-link" size={15} />
    </button>
    <button class="header-button" type="button" title="Open Sample Editor" aria-label="Open Sample Editor" onclick={() => sampleEditor.set(current)}>
      <Icon name="sliders" size={15} />
    </button>
    <button class="header-button" type="button" title="Close preview" aria-label="Close preview" onclick={audioEngine.close}>
      <Icon name="x" size={15} />
    </button>
  </section>
{/if}

<style>
  .dock {
    display: flex; align-items: center; gap: 10px; padding: 7px 16px; border-top: 1px solid var(--border-subtle);
    background: var(--bg-canvas); flex: none; font-size: 12px;
  }
  .play {
    background: var(--action-primary-bg); color: var(--action-primary-ink); width: 30px; height: 30px;
    border-radius: 50%; cursor: pointer; display: grid; place-items: center; flex: none;
  }
  .source { text-align: left; flex: 0 1 220px; min-width: 60px; cursor: pointer; font-weight: 500; }
  .source span, small { display: block; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .source:hover span { text-decoration: underline; }
  small { font-size: 11px; font-weight: 400; color: var(--ink-muted); }
  .wave { flex: 1; display: flex; padding: 0 6px; }
  .times { font: 11px var(--font-mono); color: var(--ink-secondary); font-variant-numeric: tabular-nums; }
  .error { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; flex: 1; min-width: 0; }
  [role=alert] { color: var(--status-danger); }
  @media (max-width: 760px) {
    .times, .jump { display: none; }
    .dock { gap: 4px; padding-inline: 8px; }
    .source { flex-basis: 28vw; }
  }
  @media (max-width: 490px) { .volume { display: none; } }
</style>
