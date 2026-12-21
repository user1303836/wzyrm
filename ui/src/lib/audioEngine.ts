import { get, writable } from 'svelte/store';
import { resolveApiUrl, sameOriginAuthHeaders } from './api';
import { withCorsParam } from './assetUrl';
import type { ChannelIndex } from './channels';
import type { Attachment, Item } from './types';
import type { SampleSource, SamplerPatch } from './sampler/types';
import { loudnessGain, measureLevels, type Analysis, type Levels, type MusicInfo, type NamedRegion } from './audioMetadata';
import AnalysisWorker from './audioAnalysis.worker?worker&inline';

export type AudioTarget = { item: Item; file: Attachment };
export type EditorTarget = MusicInfo & { file: Attachment; item?: Item; patch?: SamplerPatch };
export const sampleEditor = writable<EditorTarget | null>(null);
export const audioPosition = writable(0);
export const audioAnalyses = writable<Record<string, Analysis>>({});

type Track = { buffer: AudioBuffer; levels?: Levels };
type Slot = 'a' | 'b';
type Preview = {
  current?: AudioTarget;
  region?: NamedRegion;
  a?: AudioTarget;
  b?: AudioTarget;
  playing: boolean;
  loading: boolean;
  duration: number;
  volume: number;
  loop: boolean;
  auto: boolean;
  sync: boolean;
  match: boolean;
  error?: string;
};

let context: AudioContext | undefined;
export function audioContext() {
  if (!context || context.state === 'closed') context = new AudioContext({ latencyHint: 'interactive' });
  return context;
}

export function sampleSource(buffer: AudioBuffer): SampleSource {
  return {
    left: buffer.getChannelData(0),
    right: buffer.numberOfChannels > 1 ? buffer.getChannelData(1) : undefined,
    sampleRate: buffer.sampleRate
  };
}

const decoded = new Map<string, Track>();
type Pending = { result: Promise<Track>; controller: AbortController; users: number };
const pending = new Map<string, Pending>();

async function decode(file: Attachment, signal: AbortSignal): Promise<Track> {
  const content = resolveApiUrl(file.preview_url || file.content_url);
  // Old hubs cached inline audio without Vary: Origin. Web Audio needs a CORS-readable response.
  const url = new URL(content, location.href).origin === location.origin ? content : withCorsParam(content);
  const response = await fetch(url, { signal, headers: sameOriginAuthHeaders(url) });
  if (!response.ok) throw new Error('Audio unavailable. Check your connection or source drive.');
  const bytes = await response.arrayBuffer();
  const wave = bytes.byteLength >= 44 && new DataView(bytes).getUint32(8) === 0x57415645;
  const rate = file.sample_rate || (wave ? new DataView(bytes).getUint32(24, true) : 0);
  const decoder = new OfflineAudioContext(2, 1, rate >= 8000 && rate <= 96000 ? rate : 48000);
  let buffer: AudioBuffer;
  try {
    buffer = await decoder.decodeAudioData(bytes);
  } catch {
    throw new Error('This browser could not decode the audio file.');
  }
  signal.throwIfAborted();
  const track = { buffer };
  decoded.set(file.id, track);
  let size = 0, count = 0;
  for (const [id, t] of Array.from(decoded).reverse()) {
    count++;
    size += t.buffer.length * t.buffer.numberOfChannels * 4;
    if (id !== file.id && id !== preview.a?.file.id && id !== preview.b?.file.id &&
        (size > 128 * 1024 * 1024 || count > 8)) decoded.delete(id);
  }
  return track;
}

export function loadSample(file: Attachment, signal?: AbortSignal): Promise<Track> {
  signal?.throwIfAborted();
  const cached = decoded.get(file.id);
  if (cached) {
    decoded.delete(file.id);
    decoded.set(file.id, cached);
    return Promise.resolve(cached);
  }
  let task = pending.get(file.id);
  if (!task) {
    const controller = new AbortController();
    const result = decode(file, controller.signal).finally(() => {
      if (pending.get(file.id)?.controller === controller) pending.delete(file.id);
    });
    task = { result, controller, users: 0 };
    pending.set(file.id, task);
  }
  const active = task;
  active.users++;
  function release() {
    signal?.removeEventListener('abort', release);
    if (--active.users === 0 && pending.get(file.id) === active) {
      pending.delete(file.id);
      active.controller.abort();
    }
  }
  if (!signal) return active.result.finally(release);
  // An editor, an A/B pin and the preview can all be awaiting the same decode.
  signal.addEventListener('abort', release, { once: true });
  return active.result.finally(() => { if (!signal.aborted) release(); });
}

export async function analyzeFile(file: Attachment, signal: AbortSignal) {
  const track = await loadSample(file, signal);
  signal.throwIfAborted();
  const worker = new AnalysisWorker();
  let cancel: () => void = () => {};
  try {
    const result = await new Promise<Analysis>((resolve, reject) => {
      worker.onmessage = e => resolve(e.data);
      worker.onerror = () => reject(new Error('Audio analysis failed.'));
      cancel = () => reject(signal.reason);
      signal.addEventListener('abort', cancel, { once: true });
      worker.postMessage(sampleSource(track.buffer));
    });
    track.levels = result;
    audioAnalyses.update(all => ({ ...all, [file.id]: result }));
    return result;
  } finally {
    signal.removeEventListener('abort', cancel);
    worker.terminate();
  }
}

function storedVolume() {
  try {
    const value = localStorage.getItem('wzyrm_preview_volume');
    if (value !== null && +value >= 0 && +value <= 1) return +value;
  } catch {}
  return 0.75;
}

let preview: Preview = {
  playing: false, loading: false, duration: 0, volume: storedVolume(),
  loop: false, auto: true, sync: true, match: false
};
const store = writable(preview);
const instance = Symbol('preview');
let source: AudioBufferSourceNode | undefined, gain: GainNode | undefined, track: Track | undefined;
let loading: AbortController | undefined;
let started = 0, offset = 0, from = 0, to = 0, frame = 0, request = 0;

function update(changes: Partial<Preview>) {
  preview = { ...preview, ...changes };
  store.set(preview);
}

function level(t: Track) {
  if (!preview.match) return preview.volume;
  if (!t.levels) {
    const { left, right } = sampleSource(t.buffer);
    t.levels = measureLevels(left, right);
  }
  return preview.volume * loudnessGain(t.levels);
}

function position() {
  if (!source) return offset;
  const now = offset + source.context.currentTime - started;
  return now < to || !source.loop ? Math.min(to, now) : from + (now - from) % (to - from);
}

function tick() {
  audioPosition.set(position());
  frame = requestAnimationFrame(tick);
}

function halt() {
  ++request;
  loading?.abort();
  loading = undefined;
  cancelAnimationFrame(frame);
  offset = position();
  if (source) {
    source.onended = null;
    source.stop();
    source.disconnect();
    source = undefined;
  }
  gain?.disconnect();
  gain = undefined;
  track = undefined;
}

function pause() {
  halt();
  update({ playing: false, loading: false });
  audioPosition.set(offset);
}

async function play(target: AudioTarget, seconds = 0, region?: NamedRegion) {
  halt();
  const n = request;
  offset = seconds;
  audioPosition.set(seconds);
  update({ current: target, region, playing: false, loading: true, error: undefined,
    duration: (target.file.duration_ms ?? 0) / 1000 });
  try {
    const ctx = audioContext();
    loading = new AbortController();
    const [ready] = await Promise.all([loadSample(target.file, loading.signal), ctx.resume()]);
    if (n !== request) return;
    loading = undefined;
    const duration = ready.buffer.duration;
    from = region ? region.start_ms / 1000 : 0;
    to = region ? Math.min(duration, region.end_ms / 1000) : duration;
    if (to <= from) throw new Error('The region is outside this recording.');
    if (offset >= to || offset < from) offset = from;
    track = ready;
    source = ctx.createBufferSource();
    source.buffer = ready.buffer;
    source.loopStart = from;
    source.loopEnd = to;
    source.loop = preview.loop;
    gain = ctx.createGain();
    gain.gain.value = level(ready);
    source.connect(gain).connect(ctx.destination);
    source.onended = () => {
      if (n !== request) return;
      halt();
      offset = from;
      audioPosition.set(offset);
      update({ playing: false });
    };
    window.dispatchEvent(new CustomEvent('wzyrm-audio-play', { detail: instance }));
    started = ctx.currentTime;
    source.start(started, offset);
    if (!preview.loop) source.stop(started + to - offset);
    update({ playing: true, loading: false, duration });
    tick();
  } catch (e) {
    if (n !== request) return;
    halt();
    update({ playing: false, loading: false, error: e instanceof Error ? e.message : 'Could not play audio.' });
  }
}

function toggle(target = preview.current) {
  if (!target) return;
  if (target.file.id !== preview.current?.file.id) return void play(target);
  if (preview.playing || preview.loading) pause();
  else void play(target, offset, preview.region);
}

function close() {
  halt();
  audioPosition.set(offset = 0);
  update({ current: undefined, region: undefined, playing: false, loading: false, error: undefined, duration: 0 });
}

function setOption(name: 'loop' | 'match' | 'sync' | 'auto', value = !preview[name]) {
  update({ [name]: value });
  if (name === 'loop' && source && preview.current) void play(preview.current, position(), preview.region);
  if (name === 'match' && track && gain) gain.gain.setTargetAtTime(level(track), gain.context.currentTime, 0.008);
}

function setVolume(value: number) {
  const volume = Math.max(0, Math.min(1, value));
  update({ volume });
  if (gain && track) gain.gain.setTargetAtTime(level(track), gain.context.currentTime, 0.008);
  try { localStorage.setItem('wzyrm_preview_volume', String(volume)); } catch {}
}

function pin(slot: Slot, target: AudioTarget) {
  const other = slot === 'a' ? 'b' : 'a';
  const value = preview[slot]?.file.id === target.file.id ? undefined : target;
  update({ [slot]: value, [other]: preview[other]?.file.id === target.file.id ? undefined : preview[other] });
  if (value) void loadSample(target.file).catch(() => {});
}

function compare(slot: Slot) {
  const target = preview[slot];
  if (!target) return;
  const t = preview.sync ? position() : 0;
  const length = decoded.get(target.file.id)?.buffer.duration || (target.file.duration_ms ?? 0) / 1000;
  void play(target, length ? t % length : t);
}

function mount() {
  const onPlay = (e: Event) => {
    if ((e as CustomEvent).detail !== instance && (preview.playing || preview.loading)) pause();
  };
  window.addEventListener('wzyrm-audio-play', onPlay);
  return () => {
    window.removeEventListener('wzyrm-audio-play', onPlay);
    close();
    update({ a: undefined, b: undefined });
    for (const task of pending.values()) task.controller.abort();
    decoded.clear();
    pending.clear();
    audioAnalyses.set({});
    sampleEditor.set(null);
    void context?.close();
    context = undefined;
  };
}

let latestChannels: ChannelIndex | undefined;

function resolveItem(item: Item): Item {
  return latestChannels ? latestChannels.item(item) : item;
}

function syncTargets(map: (target: AudioTarget) => AudioTarget) {
  const remap = (target?: AudioTarget) => target && map(target);
  const current = remap(preview.current);
  const a = remap(preview.a);
  const b = remap(preview.b);
  if (current !== preview.current || a !== preview.a || b !== preview.b) {
    update({ current, a, b });
  }
  const editor = get(sampleEditor);
  if (editor?.item) {
    const target = map({ file: editor.file, item: editor.item });
    if (target.item !== editor.item || target.file !== editor.file) sampleEditor.set({ ...editor, ...target });
  }
}

function syncChannels(index: ChannelIndex) {
  latestChannels = index;
  syncTargets(target => {
    const item = index.item(target.item);
    return item === target.item ? target : { ...target, item };
  });
}

function syncFilenames(item: Item) {
  syncTargets(target => {
    if (target.item.id !== item.id) return target;
    const file = item.attachments?.find(att => att.id === target.file.id);
    return file && file.filename !== target.file.filename ? { item, file } : target;
  });
}

export const audioEngine = { subscribe: store.subscribe, play, pause, toggle, close, setOption, setVolume, pin, compare, mount, syncChannels, syncFilenames, resolveItem };
