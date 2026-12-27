<script lang="ts">
  import { recordFiles } from '../lib/usage';
  import { onMount, untrack } from 'svelte';
  import { fetchItem, getDownloadUrl, resolveAssetUrl, savePiece, updateItem } from '../lib/api';
  import {
    audioEngine, classifyAudioError, loadSample, sampleEditor,
    WEB_AUDIO_UNAVAILABLE_EDITOR, webAudioSupport,
    type AudioErrorKind, type EditorTarget
  } from '../lib/audioEngine';
  import { musicInfo, namedRegions, regionPatch, type NamedRegion } from '../lib/audioMetadata';
  import { olderItem } from '../lib/itemWrites';
  import { channelLabel } from '../lib/channels';
  import type { SavedLink } from '../lib/saveFeedback';
  import SaveNotice from './SaveNotice.svelte';
  import { autofocus, showDialog } from '../lib/focus';
  import { isCompositionKey, isEditing } from '../lib/hotkeys';
  import { formatAudioChannels, formatDurationPrecise } from '../lib/format';
  import { beginNativePointerDrag, forgetGeneratedFile, isTauri, prewarmDragAttachments, setBrowserAttachmentDragData } from '../lib/native';
  import { mediaSource, sampleFilename } from '../lib/pieces';
  import type { Item } from '../lib/types';
  import { envelopePoints } from '../lib/sampler/controlGraphics';
  import { timeStretchAlgorithms } from '../lib/sampler/dsp/registry';
  import type { PcmDepth } from '../lib/sampler/dsp/renderWav';
  import { editorSession } from '../lib/sampler/session';
  import { compilePatch, defaultPatch, normalizePatch, type Envelope, type SamplerPatch } from '../lib/sampler/types';
  import type { Pyramid, RenderedWave } from '../lib/sampler/waveformData';
  import Icon from './Icon.svelte';
  import RegionChip from './RegionChip.svelte';
  import MediaToolsPrompt from './MediaToolsPrompt.svelte';
  import SampleControl from './SampleControl.svelte';
  import SampleEngine from './SampleEngine.svelte';
  import SampleWaveform from './SampleWaveform.svelte';

  let { target, onSaved, onUpdated, onClose }: {
    target: EditorTarget;
    onSaved: (item: Item) => SavedLink;
    onUpdated: (item: Item) => void;
    onClose: () => void;
  } = $props();

  const file = $derived(target.file);
  const defaultName = untrack(() => sampleFilename(file).slice(0, -4));
  const native = isTauri();
  let prompt = $state<ReturnType<typeof MediaToolsPrompt>>();
  const algorithms = timeStretchAlgorithms();
  let item = $state.raw(untrack(() => target.item));
  $effect(() => {
    if (target.sourceUnavailable) {
      if (item) {
        item = undefined;
        if (errorKind !== 'unsupported') fail('The source post is unavailable. You can still export the WAV.');
      }
      return;
    }
    const next = target.item;
    if (!next) return;
    if (!item) {
      item = next;
      return;
    }
    if (next.id !== item.id) return;
    if (next !== item && !olderItem(next, item)) {
      item = next;
    } else if (next.channel_id !== item.channel_id || next.channel_slug !== item.channel_slug || next.thread_id !== item.thread_id) {
      item = { ...item, channel_id: next.channel_id, channel_slug: next.channel_slug, thread_id: next.thread_id };
    }
  });
  let session = $state.raw<ReturnType<typeof editorSession>>();
  let waveform = $state<ReturnType<typeof SampleWaveform>>();
  let pyramid = $state.raw<Pyramid>();
  let patch = $state.raw<SamplerPatch>(defaultPatch(0));
  let meter = $state.raw<Float64Array>(new Float64Array(6));
  let bits = $state<PcmDepth>(24);
  let wav = $state.raw<{ result: RenderedWave; url: string }>();
  let name = $state(defaultName);
  let previousName = '';
  let warmed = false;
  let mode = $state('');
  let error = $state('');
  let errorKind = $state<AudioErrorKind | undefined>();
  let notice = $state<string | SavedLink>('');
  let playing = $state(false);
  let held = $state(false);
  let saving = $state(false);
  let preparingDrag = $state(false);
  let regionDraft = $state<{ name: string }>();
  let busy = $state(false);
  let activeRegion = $state('');
  let disposed = false;
  const controller = new AbortController();
  let loadRetryable = $state(false);
  const source = $derived(session?.source);
  const frames = $derived(source?.left.length ?? 1);
  const rate = $derived(source?.sampleRate ?? 48000);
  const p = $derived(compilePatch(patch, frames, rate));
  const level = $derived(p.sustain ? (20 * Math.log10(p.sustain)).toFixed(1) + ' dB' : 'Mute');
  const music = $derived.by(() => {
    const fallback = musicInfo(file);
    return { bpm: target.bpm ?? fallback.bpm, key: target.key ?? fallback.key };
  });
  const regions = $derived(item ? namedRegions(item, file) : []);
  const piece = $derived({ ...mediaSource(file), derived_kind: 'audio_edit' as const, patch });
  export function currentEdit() {
    return piece;
  }
  const filename = $derived(sampleFilename(file, name));
  const output = $derived(wav && { result: wav.result, file: {
    ...file, filename, mime_type: 'audio/wav', size_bytes: wav.result.wav.size, content_url: wav.url
  } });
  const position = $derived(playing ? Math.max(0, meter[1] - patch.startSec) * p.stretchRatio : 0);
  const exceeded = $derived(playing && Math.max(meter[2], meter[3]) > 1);

  function bounce(result?: RenderedWave) {
    if (wav) URL.revokeObjectURL(wav.url);
    wav = result ? { result, url: URL.createObjectURL(result.wav) } : undefined;
    warmed = false;
  }

  $effect(() => {
    if (!native || !output) return;
    const generated = output.file;
    return () => forgetGeneratedFile(generated);
  });

  function warmDrag() {
    if (!native || !output) return;
    warmed = true;
    prewarmDragAttachments([output.file], { eager: true });
  }

  function nameKey(e: KeyboardEvent & { currentTarget: HTMLInputElement }) {
    e.stopPropagation();
    if (isCompositionKey(e) || (e.key !== 'Escape' && e.key !== 'Enter')) return;
    e.preventDefault();
    if (e.key === 'Escape') name = previousName;
    e.currentTarget.blur();
  }

  function fail(message: string, kind?: AudioErrorKind) {
    error = message;
    if (kind !== undefined) errorKind = kind;
  }

  onMount(() => {
    audioEngine.pause();
    window.dispatchEvent(new CustomEvent('wzyrm-audio-play'));
    if (!item && !target.sourceUnavailable) fetchItem(file.item_id, controller.signal).then(result => {
      if (disposed) return;
      const resolved = audioEngine.resolveItem(result);
      item = resolved;
      sampleEditor.update(cur => cur && cur.file.id === file.id && !cur.item ? { ...cur, item: resolved } : cur);
    }).catch(() => {
      if (!disposed && errorKind !== 'unsupported') fail('The source post is unavailable. You can still export the WAV.');
    });
    loadSource();
    return () => {
      disposed = true;
      controller.abort();
      session?.dispose();
      bounce();
    };
  });

  function loadSource() {
    loadRetryable = false;
    error = '';
    errorKind = undefined;
    if (!webAudioSupport().supported) {
      fail(WEB_AUDIO_UNAVAILABLE_EDITOR, 'unsupported');
      return;
    }
    loadSample(file, controller.signal).then(({ buffer }) => {
      if (disposed) return;
      session = editorSession(buffer, {
        waveform: data => pyramid = data,
        bounce,
        ready: value => mode = value,
        status: data => {
          meter = data;
          playing = Boolean(data[0]);
          if (!playing) held = false;
        },
        error: message => {
          const info = classifyAudioError(message, message, undefined, WEB_AUDIO_UNAVAILABLE_EDITOR);
          fail(info.message, info.kind);
        }
      });
      change(target.patch ?? defaultPatch(buffer.duration));
    }).catch(e => {
      if (disposed) return;
      const info = classifyAudioError(e, 'Could not load this sample.', undefined, WEB_AUDIO_UNAVAILABLE_EDITOR);
      loadRetryable = !session && info.retryable;
      fail(info.message, info.kind);
    });
  }

  function change(next: SamplerPatch) {
    patch = normalizePatch(next, frames, rate);
    session?.update(patch, bits);
    notice = '';
    activeRegion = '';
  }

  function adsr(delta: Partial<Envelope>) {
    change({ ...patch, adsr: { ...patch.adsr, ...delta } });
  }

  function stretch(delta: Partial<SamplerPatch['timestretch']>) {
    change({ ...patch, timestretch: { ...patch.timestretch, ...delta } });
  }

  function reset() {
    stop();
    change(defaultPatch(frames / rate));
    waveform?.fit();
  }

  function stop() {
    held = playing = false;
    session?.stop();
  }

  function trigger(gate = false, offset = 0) {
    if (!mode) return;
    playing = true;
    held = gate;
    session?.trigger(gate, offset);
  }

  function release() {
    if (!held) return;
    held = false;
    session?.release();
  }

  function keydown(e: KeyboardEvent) {
    if (isCompositionKey(e) || e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented) return;
    if (isEditing(e)) return;
    const key = e.key.toLowerCase();
    if (key === ' ' && e.target instanceof HTMLButtonElement && !e.target.hasAttribute('data-handle')) return;
    if (![' ', 'l', 'z'].includes(key)) return;
    e.preventDefault();
    if (e.repeat) return;
    if (key === ' ') playing ? stop() : trigger();
    else if (key === 'z') trigger(true);
    else change({ ...patch, loop: !patch.loop });
  }

  async function save() {
    if (!output || saving || !item) return;
    const rendered = output, savedPiece = piece;
    saving = true;
    try {
      const post = await savePiece(item.channel_id, savedPiece, { file: rendered.result.wav, name: rendered.file.filename });
      if (!disposed) {
        notice = onSaved(post);
      }
    } catch (e) {
      if (!disposed) fail(e instanceof Error ? e.message : 'Could not save this WAV.');
    } finally {
      saving = false;
    }
  }

  async function editRegion(removeId?: string) {
    const draft = regionDraft;
    const name = draft?.name.trim() ?? '';
    if (!item || busy || (!removeId && !name)) return;
    const start_ms = Math.round(patch.startSec * 1000), end_ms = Math.round(patch.endSec * 1000);
    if (!removeId && start_ms >= end_ms) return fail('Choose a region at least one millisecond long.');
    const id = removeId || crypto.getRandomValues(new Uint32Array(3)).join('-');
    const value = removeId ? null : { name, start_ms, end_ms };
    busy = true;
    try {
      const updated = await updateItem(item.id, { metadata_patch: regionPatch(file, id, value) });
      if (disposed) return;
      item = updated;
      onUpdated(updated);
      if (!removeId && regionDraft === draft && draft?.name.trim() === name &&
          Math.round(patch.startSec * 1000) === start_ms && Math.round(patch.endSec * 1000) === end_ms) {
        regionDraft = undefined;
      }
    } catch (e) {
      if (!disposed) fail(e instanceof Error ? e.message : 'Could not update this region.');
    } finally {
      busy = false;
    }
  }

  function audition(region: NamedRegion) {
    if (activeRegion === region.id && playing) return stop();
    change({ ...patch, startSec: region.start_ms / 1000, endSec: region.end_ms / 1000 });
    activeRegion = region.id;
    waveform?.fit();
    trigger();
  }
</script>

<svelte:window onkeydown={keydown} onkeyup={e => { if (e.key.toLowerCase() === 'z') release(); }} onblur={release} />

<dialog data-wzyrm-part="sample-editor" data-engine={mode} use:showDialog aria-label="Sample Editor"
  oncancel={e => { e.preventDefault(); if (regionDraft) regionDraft = undefined; else onClose(); }}>
  <header data-tauri-drag-region>
    <div class="identity">
      <Icon name="waveform" size={19} />
      <div class="file">
        <label class="output-name" title="Rename WAV">
          <input type="text" aria-label="Sample name" autocomplete="off" spellcheck="false" bind:value={name}
            placeholder={defaultName} maxlength="200"
            onfocus={e => { previousName = name; e.currentTarget.select(); }}
            oninput={() => notice = ''} onkeydown={nameKey} onkeyup={e => e.stopPropagation()}
            onblur={() => {
              name = filename.slice(0, -4);
              if (warmed) warmDrag();
            }} />
          {#if !/\.wav\s*$/i.test(name)}<span>.wav</span>{/if}
          <Icon name="pencil" size={14} />
        </label>
        <div class="metadata">
          <span class="source" title={file.filename}>From {file.filename}</span>
          {#if source}<span>{rate / 1000} kHz</span>{/if}
          {#if file.bit_depth}<span>{file.bit_depth}-bit</span>{/if}
          {#if file.audio_channels}<span>{formatAudioChannels(file.audio_channels)}</span>{/if}
          {#if music.bpm}<span>{music.bpm} BPM</span>{/if}
          {#if music.key}<span>{music.key}</span>{/if}
        </div>
      </div>
    </div>
    <div class="transport">
      <button type="button" class="play" disabled={!mode} title="Play or stop (Space)" aria-label={playing ? 'Stop sample' : 'Play sample'}
        onclick={() => playing ? stop() : trigger()}>
        <Icon name={playing ? 'stop' : 'play'} size={15} />
      </button>
      <button type="button" disabled={!mode} aria-pressed={held} class="header-button gate" class:active={held}
        title="Hold to audition sustain and release (Z)"
        onpointerdown={e => { if (e.button === 0) { e.currentTarget.setPointerCapture(e.pointerId); trigger(true); } }}
        onpointerup={release} onpointercancel={release} onlostpointercapture={release}
        onkeydown={e => { if ((e.key === 'Enter' || e.key === ' ') && !e.repeat) trigger(true); }}
        onkeyup={e => { if (e.key === 'Enter' || e.key === ' ') release(); }} onblur={release}>
        Audition <kbd>Z</kbd>
      </button>
      <button type="button" class="header-button" class:active={patch.loop} aria-pressed={patch.loop}
        title="Loop (L)" onclick={() => change({ ...patch, loop: !patch.loop })}>
        <Icon name="repeat" size={15} />Loop
      </button>
      <span class="time" class:danger={exceeded}>{formatDurationPrecise(position * 1000)} / {formatDurationPrecise(p.duration * 1000)}</span>
    </div>
    <button type="button" class="header-button close" aria-label="Close Sample Editor" onclick={onClose}>
      <Icon name="x" size={16} />
    </button>
  </header>
  {#if source && pyramid}
    <SampleWaveform bind:this={waveform} {source} {pyramid} rendered={wav?.result} {patch} {meter}
      onPatch={change} onSeek={seconds => trigger(false, seconds)} />
    <div class="region-bar">
      {#if regionDraft}
        <form onsubmit={e => { e.preventDefault(); void editRegion(); }}>
          <input type="text" use:autofocus aria-label="Region name" placeholder="Region name" maxlength="64" bind:value={regionDraft.name} />
          <button type="submit" class="header-button" disabled={!regionDraft.name.trim() || busy}>Save region</button>
          <button type="button" class="header-button" aria-label="Cancel region" onclick={() => regionDraft = undefined}>
            <Icon name="x" size={13} />
          </button>
        </form>
      {:else}
        <button type="button" class="header-button" title="Name the current trim range" disabled={!item}
          onclick={() => regionDraft = { name: '' }}><Icon name="bookmark" size={14} />Save region</button>
      {/if}
      <div class="chips">
        {#each regions as region (region.id)}
          <RegionChip {file} {region} active={activeRegion === region.id && playing} onError={fail} onNeedsTools={() => prompt?.show()}
            onAudition={() => audition(region)} onRemove={() => editRegion(region.id)} />
        {/each}
      </div>
      <span class="selection">{(patch.endSec - patch.startSec).toFixed(3)} s selected</span>
    </div>

    <MediaToolsPrompt bind:this={prompt} />
    <div class="parameters">
      <section class="trim">
        <h3>Trim &amp; fades</h3>
        <div class="pairs">
          <SampleControl kind="start" label="Start" value={patch.startSec} defaultValue={0} max={patch.endSec - 1 / rate}
            step={1 / rate} wheelStep={0.01} precision={5} unit="s"
            onChange={startSec => change({ ...patch, startSec })} />
          <SampleControl kind="end" label="End" value={patch.endSec} defaultValue={frames / rate} min={patch.startSec + 1 / rate} max={frames / rate}
            step={1 / rate} wheelStep={0.01} precision={5} unit="s"
            onChange={endSec => change({ ...patch, endSec })} />
          <SampleControl kind="fadeIn" scale="time" label="Fade in" value={patch.fadeInSec * 1000} defaultValue={0} max={p.duration * 1000}
            step={0.1} wheelStep={5} precision={1} unit="ms" onChange={ms => change({ ...patch, fadeInSec: ms / 1000 })} />
          <SampleControl kind="fadeOut" scale="time" label="Fade out" value={patch.fadeOutSec * 1000} defaultValue={0} max={p.duration * 1000}
            step={0.1} wheelStep={5} precision={1} unit="ms" onChange={ms => change({ ...patch, fadeOutSec: ms / 1000 })} />
        </div>
      </section>
      <section class="envelope">
        <h3>Amplitude envelope
          <svg viewBox="-1 -1 102 18" aria-hidden="true">
            <polyline points={envelopePoints(p)} stroke="currentColor" fill="none" stroke-width="1.5" stroke-linejoin="round" />
          </svg>
        </h3>
        <div class="stages">
          <SampleControl kind="fader" scale="time" label="Attack" value={p.attackSec * 1000} defaultValue={0} max={(p.duration - p.decaySec - p.releaseSec) * 1000}
            step={0.1} wheelStep={5} precision={1} unit="ms" onChange={ms => adsr({ attackSec: ms / 1000 })} />
          <SampleControl kind="fader" scale="time" label="Decay" value={p.decaySec * 1000} defaultValue={0} max={(p.duration - p.attackSec - p.releaseSec) * 1000}
            step={0.1} wheelStep={5} precision={1} unit="ms" onChange={ms => adsr({ decaySec: ms / 1000 })} />
          <SampleControl kind="fader" label="Sustain" value={p.sustain * 100} defaultValue={100} max={100} step={1} wheelStep={5} unit="%"
            onChange={percent => adsr({ sustain: percent / 100 })} />
          <SampleControl kind="fader" scale="time" label="Release" value={p.releaseSec * 1000} defaultValue={0} max={(p.duration - p.attackSec - p.decaySec) * 1000}
            step={0.1} wheelStep={5} precision={1} unit="ms" onChange={ms => adsr({ releaseSec: ms / 1000 })} />
        </div>
        <div class="curves">
          {#each [['Attack curve', 'attackCurve'], ['Decay curve', 'decayCurve'], ['Release curve', 'releaseCurve']] as const as [label, field]}
            {#if field === 'releaseCurve'}<span class="level" title="Sustain level">{level}</span>{/if}
            <SampleControl kind={field === 'attackCurve' ? 'rise' : 'fall'} scale="bipolar" {label}
              value={p[field]} defaultValue={0} min={-1} max={1} step={0.01} wheelStep={0.05} precision={2}
              onChange={value => adsr({ [field]: value })} />
          {/each}
        </div>
      </section>
      <section class="tune">
        <h3>Pitch &amp; level <span>{p.pitchRatio.toFixed(3)}×</span></h3>
        <div class="pairs">
          <SampleControl scale="bipolar" label="Transpose" value={patch.transposeSemitones} defaultValue={0} min={-24} max={24} step={0.1} wheelStep={1} dragStep={1} precision={1} unit="st"
            onChange={transposeSemitones => change({ ...patch, transposeSemitones })} />
          <SampleControl scale="bipolar" label="Detune" value={patch.detuneCents} defaultValue={0} min={-100} max={100} step={1} wheelStep={5} unit="ct"
            onChange={detuneCents => change({ ...patch, detuneCents })} />
          <SampleControl scale="bipolar" label="Volume" value={patch.volumeDb} defaultValue={0} min={-48} max={12} step={0.1} wheelStep={0.5} precision={1} unit="dB"
            onChange={volumeDb => change({ ...patch, volumeDb })} />
        </div>
      </section>
    </div>

    <div class="stretch">
      <div class="engine">
        <div class="algorithm">
          <button type="button" class="header-button" class:active={p.stretch} aria-pressed={p.stretch}
            onclick={() => stretch({ enabled: !p.stretch })}>
            <span class="switch"></span>Time stretch
          </button>
          <div class="modes" role="radiogroup" aria-label="Time stretch algorithm">
            {#each algorithms as option (option.id)}
              <label title={option.name} class:selected={patch.timestretch.algorithm === option.id}>
                <input type="radio" name="stretch-algorithm" value={option.id} checked={patch.timestretch.algorithm === option.id}
                  onchange={() => stretch({ algorithm: option.id })} />
                {option.id === 'akai-s950' ? 'Akai S950' : option.id === 'grain-texture' ? 'Grain' : option.name}
              </label>
            {/each}
          </div>
        </div>
        <div class="diagram"><SampleEngine settings={p} /></div>
      </div>
      <div class="ratio">
        <SampleControl kind="compact" scale="ratio" label="Stretch ratio" value={patch.timestretch.stretchRatio * 100} defaultValue={100}
          min={25} max={400} unit="%" step={1} wheelStep={5}
          disabled={!p.stretch} onChange={value => stretch({ stretchRatio: value / 100 })} />
        <div class="multipliers">
          <button type="button" aria-label="Halve stretch" disabled={!p.stretch || p.stretchRatio <= 0.25}
            onclick={() => stretch({ stretchRatio: p.stretchRatio / 2 })}>0.5×</button>
          <button type="button" aria-label="Double stretch" disabled={!p.stretch || p.stretchRatio >= 4}
            onclick={() => stretch({ stretchRatio: p.stretchRatio * 2 })}>2×</button>
        </div>
      </div>
      <div class="texture">
        {#if patch.timestretch.algorithm === 'grain-texture'}
          <SampleControl kind="compact" label="Grain size" value={p.grainSizeMs} defaultValue={65} min={5} max={260}
            step={0.1} wheelStep={1} precision={1} unit="ms" disabled={!p.stretch} onChange={grainSizeMs => stretch({ grainSizeMs })} />
          <SampleControl kind="compact" label="Flux" value={p.flux * 100} defaultValue={25} max={100} wheelStep={5}
            step={1} unit="%" disabled={!p.stretch} onChange={percent => stretch({ flux: percent / 100 })} />
        {:else}
          <SampleControl kind="compact" label="Cycle" value={p.cycleMs} defaultValue={35} min={5} max={100}
            step={0.1} wheelStep={1} precision={1} unit="ms" disabled={!p.stretch} onChange={cycleMs => stretch({ cycleMs })} />
          <SampleControl kind="compact" label="Crossfade" value={p.crossfadeRatio * 100} defaultValue={25} min={5} max={50} wheelStep={5}
            step={1} unit="%" disabled={!p.stretch} onChange={percent => stretch({ crossfadeRatio: percent / 100 })} />
        {/if}
      </div>
      <div class="length">Output <strong>{p.duration.toFixed(3)} s</strong></div>
    </div>

    <footer>
      <button type="button" class="header-button" onclick={reset}><Icon name="refresh" size={14} />Reset</button>
      <span class="notice flex items-center" role="status">
        <SaveNotice notice={notice || (!output && !error ? 'Preparing WAV…' : '')} />
      </span>
      <div class="picker">
        <select aria-label="WAV bit depth" value={bits} onchange={e => {
          bits = Number(e.currentTarget.value) as PcmDepth;
          session?.update(patch, bits);
        }}>
          <option value={16}>16-bit WAV</option>
          <option value={24}>24-bit WAV</option>
        </select>
        <Icon name="chevron-down" size={14} />
      </div>
      {#if output && !native}
        <a class="header-button" download={output.file.filename} href={output.file.content_url} title="Download WAV" aria-label="Download WAV"
          onclick={() => recordFiles('download', [file])}>
          <Icon name="download" size={15} />
        </a>
      {/if}
      <button class="drag" type="button" draggable={!native && !!output} disabled={!output}
        title="Drag edited sample into DAW or Finder"
        onpointerenter={warmDrag}
        onpointerdown={e => {
          const rendered = output;
          if (native && rendered) {
            beginNativePointerDrag(e, () => [rendered.file], {
              onPreparingChange: value => preparingDrag = value,
              onError: fail
            });
          }
        }}
        ondragstart={e => {
          if (native || !output) return;
          setBrowserAttachmentDragData(e, output.file);
          e.dataTransfer?.items.add(new File([output.result.wav], output.file.filename, { type: 'audio/wav' }));
        }}>
        <Icon name="grip" size={14} />{preparingDrag ? 'Preparing…' : 'Drag WAV'}
      </button>
      <button type="button" class="save" disabled={saving || !output || !item} onclick={save}>
        {saving ? 'Saving…' : item?.channel_slug ? 'Save to ' + channelLabel(item.channel_slug) : 'Save WAV'}
      </button>
    </footer>
  {:else if !error}
    <div class="loading">Preparing sample…</div>
  {/if}
  {#if error}
    <div role="alert" class="error">
      <span>{error}</span>
      {#if loadRetryable}<button type="button" class="header-button" onclick={loadSource}>Retry</button>{/if}
      {#if errorKind === 'unsupported' && !file.source_offline && file.content_url}
        <a class="header-button" href={resolveAssetUrl(file.content_url)} target="_blank" rel="noopener noreferrer">Open original</a>
        <a class="header-button" href={getDownloadUrl(file.content_url)} download={file.filename}
          onclick={() => recordFiles('download', [file])}>Download original</a>
      {/if}
      {#if source && pyramid}<button type="button" class="header-button" onclick={() => { error = ''; errorKind = undefined; }}><Icon name="x" size={14} /></button>{/if}
    </div>
  {/if}
</dialog>

<style>
  dialog {
    margin: auto; width: min(1180px, 94vw); max-width: none; max-height: 94dvh; overflow-y: auto;
    padding: 0; color: var(--ink-primary); background: var(--bg-canvas); font-size: 12px;
    border: 1px solid var(--border-subtle); border-radius: var(--radius-overlay); box-shadow: var(--shadow-popover);
    font-variant-numeric: tabular-nums;
  }
  dialog::backdrop { background: var(--bg-overlay); }
  header, .identity, .transport, .metadata, .region-bar, .chips, form, .ratio, .multipliers, footer, .error {
    display: flex; align-items: center;
  }
  header { padding: 11px 16px 11px 20px; gap: 16px; }
  .identity { gap: 11px; flex: 1; min-width: 0; color: var(--ink-secondary); }
  .file { min-width: 0; }
  .output-name {
    display: flex; align-items: center; width: fit-content; max-width: 100%; padding: 1px 5px; margin-left: -5px;
    border-radius: var(--radius-control); cursor: text; font-size: 14.5px; font-weight: 600; letter-spacing: -0.018em;
  }
  .output-name input { field-sizing: content; min-width: 1ch; color: var(--ink-primary); text-overflow: ellipsis; }
  .output-name span { font-weight: 500; }
  .output-name :global(svg) { margin-left: 7px; color: var(--ink-muted); }
  .output-name:hover { background: var(--bg-hover); }
  .output-name:focus-within { background: var(--bg-subtle); outline: 2px solid var(--accent); outline-offset: 1px; }
  .output-name input:focus-visible { outline: none !important; }
  .source, .metadata, .selection, .notice, .save { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .metadata { margin-top: 3px; gap: 9px; color: var(--ink-muted); font: 10.5px var(--font-mono); }
  .source { font: 11px var(--font-sans); }
  .transport { gap: 6px; }
  .play {
    width: 31px; height: 31px; display: grid; place-items: center; cursor: pointer; border-radius: 50%;
    background: var(--action-primary-bg); color: var(--action-primary-ink); margin-right: 3px;
  }
  .gate { touch-action: none; user-select: none; }
  kbd { font: 10px var(--font-mono); padding: 1px 4px; border: 1px solid var(--border-strong); border-radius: 4px; }
  .time { margin-left: 6px; color: var(--ink-secondary); font: 11px var(--font-mono); }
  .time.danger, .error { color: var(--status-danger); }
  .region-bar { min-height: 38px; padding: 4px 15px; gap: 10px; border-bottom: 1px solid var(--border-hairline); }
  .region-bar button { font-size: 11.5px; }
  form { gap: 4px; }
  form input[type=text], select {
    height: 28px; padding: 0 7px; color: var(--ink-primary); border: 1px solid var(--border-subtle); border-radius: var(--radius-control);
  }
  input::placeholder { color: var(--ink-muted); }
  .chips { gap: 5px; overflow-x: auto; min-width: 0; scrollbar-width: thin; }
  .selection { margin-left: auto; color: var(--ink-muted); font: 11px var(--font-mono); flex: none; }
  .parameters { display: grid; grid-template-columns: 1.08fr 1.5fr 1fr; }
  section { padding: 14px 20px 16px; min-width: 0; display: grid; grid-template-rows: auto 1fr; }
  section + section { border-left: 1px solid var(--border-hairline); }
  h3 {
    display: flex; justify-content: space-between; align-items: center; height: 20px;
    font-size: 12.5px; letter-spacing: -0.015em; font-weight: 600; margin-bottom: 10px;
  }
  h3 span, .level { color: var(--ink-muted); font: 11px var(--font-mono); }
  h3 svg { width: 96px; color: var(--ink-secondary); }
  .pairs, .stages, .curves { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); }
  .trim .pairs { grid-template-columns: 1fr 1fr; column-gap: 14px; row-gap: 10px; }
  .tune .pairs { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .curves { align-items: center; margin-top: 6px; }
  .level { text-align: center; }
  .stretch {
    display: grid; grid-template-columns: 1.38fr 1.23fr 1.72fr auto; gap: clamp(12px, 3vw, 42px); align-items: center;
    padding: 12px 20px; background: var(--bg-sidebar); border-block: 1px solid var(--border-hairline);
  }
  .engine, .ratio { display: flex; align-items: center; gap: clamp(10px, 1.6vw, 24px); min-width: 0; }
  .texture { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: inherit; }
  .diagram { width: min(95px, 100%); }
  .algorithm { display: grid; gap: 6px; justify-items: start; flex: none; }
  .algorithm button { padding: 0; height: 21px; color: var(--ink-primary); background: none; }
  .algorithm button:hover { color: var(--accent); }
  .modes { display: flex; gap: 2px; padding: 2px; border-radius: var(--radius-control); background: var(--bg-selected); }
  .modes label {
    position: relative; cursor: pointer; padding: 4px 11px; border-radius: 4px; font-size: 11.5px;
    font-weight: 500; line-height: 16px; color: var(--ink-secondary); white-space: nowrap;
  }
  .modes input { position: absolute; inset: 0; appearance: none; cursor: pointer; width: 100%; border-radius: inherit; }
  .modes label:not(.selected):hover { color: var(--ink-primary); }
  .modes .selected { background: var(--action-primary-bg); color: var(--action-primary-ink); }
  .switch { width: 23px; height: 14px; background: var(--ink-muted); padding: 2px; border-radius: 8px; }
  .switch::after { display: block; content: ''; width: 10px; height: 10px; border-radius: 50%; background: var(--bg-canvas); transition: transform 100ms; }
  .active .switch { background: var(--accent); }
  .active .switch::after { background: var(--accent-fg); transform: translateX(9px); }
  .multipliers { border: 1px solid var(--border-strong); border-radius: var(--radius-control); }
  .multipliers button {
    font: 11px var(--font-mono); cursor: pointer; padding: 5px 7px; white-space: nowrap;
    color: var(--ink-secondary);
  }
  .multipliers button + button { border-left: 1px solid var(--border-strong); }
  .multipliers button:hover:not(:disabled) { background: var(--bg-hover); color: var(--ink-primary); }
  .length { text-align: right; font-size: 11px; color: var(--ink-secondary); }
  .length strong { display: block; white-space: nowrap; margin-top: 3px; color: var(--ink-primary); font: 14px var(--font-mono); }
  footer { gap: 8px; padding: 11px 16px; }
  .picker { position: relative; color: var(--ink-secondary); }
  .picker :global(svg) { position: absolute; right: 6px; top: 50%; transform: translateY(-50%); pointer-events: none; }
  select { cursor: pointer; color: inherit; background: var(--bg-canvas); font-size: 11.5px; appearance: none; padding-right: 24px; }
  select:hover { border-color: var(--border-strong); }
  .notice { min-width: 0; color: var(--ink-secondary); font-size: 11.5px; flex: 1; }
  .drag, .save { border-radius: var(--radius-control); height: 30px; font-size: 12px; font-weight: 500; white-space: nowrap; }
  .drag { display: inline-flex; align-items: center; gap: 5px; padding: 0 10px 0 7px; border: 1px solid var(--border-strong); cursor: grab; }
  .drag:active { cursor: grabbing; }
  .drag:hover { background: var(--bg-hover); }
  .save { padding-inline: 13px; color: var(--action-primary-ink); background: var(--action-primary-bg); cursor: pointer; max-width: 34%; }
  .play:hover, .save:hover { background: var(--action-primary-hover); }
  button:disabled { color: var(--ink-muted); cursor: default; }
  .play:disabled, .save:disabled { color: var(--action-primary-ink); background: var(--ink-secondary); }
  .error { gap: 8px; flex-wrap: wrap; padding: 12px 20px; }
  .loading { display: grid; place-items: center; height: 42vh; color: var(--ink-secondary); }
  @media (max-width: 1150px) {
    section { padding-inline: 13px; }
    .parameters { grid-template-columns: 1.07fr 1.38fr 1fr; }
    .stretch { gap: 15px; padding-inline: 14px; }
  }
  @media (max-height: 800px), (min-width: 640px) and (max-width: 980px) {
    section { padding-block: 10px; }
    h3 { margin-bottom: 6px; }
    .stretch { padding-block: 9px; }
    footer { padding-block: 9px; }
  }
  @media (max-width: 980px) {
    .parameters { grid-template-columns: 1.35fr 1fr; }
    .trim { grid-column: 1 / -1; display: flex; align-items: center; gap: 16px; }
    .trim h3 { margin: 0; }
    .trim .pairs { flex: 1; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 8px; }
    .envelope, .tune { border-top: 1px solid var(--border-hairline); }
    .envelope { border-left: 0; }
    .stretch { grid-template-columns: 1.3fr 1fr 1fr; gap: 8px 18px; }
    .engine { grid-column: 1 / 3; }
    .algorithm { display: flex; align-items: center; gap: 15px; }
    .diagram { width: 78px; }
    .length { grid-column: 3; grid-row: 1; }
    .texture { grid-column: 2 / 4; }
    .metadata span:nth-child(n+4) { display: none; }
  }
  @media (max-width: 740px) {
    header { padding: 10px; gap: 8px; }
    .trim { gap: 10px; }
    .stretch { gap: 8px 10px; }
    .ratio { gap: 6px; }
    .multipliers button { padding-inline: 5px; }
  }
  @media (max-width: 639px) {
    header { flex-wrap: wrap; }
    .transport { order: 1; flex-basis: 100%; }
    .time { margin-left: auto; }
    .selection { display: none; }
    .region-bar { flex-wrap: wrap; padding-inline: 8px; }
    .chips:empty { display: none; }
    .parameters { display: block; }
    section + section { border-left: 0; }
    .trim { display: grid; gap: 8px; }
    .trim .pairs { grid-template-columns: 1fr 1fr; gap: 14px 10px; }
    .stretch { grid-template-columns: minmax(0, 1fr) auto; padding: 12px; gap: 10px; }
    .engine, .texture { grid-column: 1 / -1; }
    .algorithm { display: grid; gap: 6px; }
    .diagram { margin-left: auto; width: 92px; }
    .length { grid-column: 2; grid-row: 2; }
    .ratio { gap: 12px; }
    footer { gap: 5px; padding: 9px; }
  }
  @media (max-width: 510px) {
    footer { flex-wrap: wrap; gap: 8px; }
    .drag, .save { max-width: none; flex: 1 1 calc(50% - 4px); justify-content: center; }
  }
  @media (max-width: 365px) {
    .multipliers { flex-direction: column; }
    .multipliers button + button { border-left: none; border-top: 1px solid var(--border-strong); }
    .transport { gap: 3px; }
    .transport kbd { display: none; }
    .time { white-space: nowrap; font-size: 10.5px; }
  }
</style>
