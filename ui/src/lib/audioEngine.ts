import { get, writable } from 'svelte/store';
import { resolveApiUrl, sameOriginAuthHeaders } from './api';
import { withCorsParam } from './assetUrl';
import type { ChannelIndex } from './channels';
import type { Attachment, Item, TrashEntry } from './types';
import type { SampleSource, SamplerPatch } from './sampler/types';
import { loudnessGain, measureLevels, type Analysis, type Levels, type MusicInfo, type NamedRegion } from './audioMetadata';
import {
  AudioCapabilityError,
  AudioPlaybackError,
  classifyAudioError,
  getAudioContextCtor,
  getOfflineAudioContextCtor,
  matchesAudioContainer,
  reconcileAudioSlotsForAttachmentRemoval,
  reconcileAudioSlotsForContainerRemoval,
  reconcileAudioSlotsForItem,
  reconcileAudioSlotsForPage,
  WEB_AUDIO_UNAVAILABLE_ANALYSIS,
  WEB_AUDIO_UNAVAILABLE_EDITOR,
  WEB_AUDIO_UNAVAILABLE_PLAYBACK,
  webAudioSupport,
  type AudioErrorKind,
  type AudioReconcileResult,
  type AudioTarget
} from './audioPlaybackState';
import AnalysisWorker from './audioAnalysis.worker?worker&inline';

export {
  AudioCapabilityError,
  AudioPlaybackError,
  classifyAudioError,
  WEB_AUDIO_UNAVAILABLE_ANALYSIS,
  WEB_AUDIO_UNAVAILABLE_EDITOR,
  WEB_AUDIO_UNAVAILABLE_PLAYBACK,
  webAudioSupport,
  type AudioErrorKind,
  type AudioTarget
};
export type EditorTarget = MusicInfo & { file: Attachment; item?: Item; patch?: SamplerPatch; sourceUnavailable?: boolean };
export const sampleEditor = writable<EditorTarget | null>(null);
export const audioPosition = writable(0);
export const audioAnalyses = writable<Record<string, Analysis>>({});

type Track = { itemId: string; channelId?: string; threadId?: string | null; buffer: AudioBuffer; levels?: Levels };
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
  errorKind?: AudioErrorKind;
  errorRetryable?: boolean;
};

let context: AudioContext | undefined;
export function audioContext() {
  const Ctor = getAudioContextCtor();
  if (!Ctor) throw new AudioCapabilityError(WEB_AUDIO_UNAVAILABLE_PLAYBACK);
  if (!context || context.state === 'closed') {
    try {
      context = new Ctor({ latencyHint: 'interactive' });
    } catch {
      throw new AudioCapabilityError(WEB_AUDIO_UNAVAILABLE_PLAYBACK);
    }
  }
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
type Pending = { itemId: string; channelId?: string; threadId?: string | null; result: Promise<Track>; controller: AbortController; users: number };
const pending = new Map<string, Pending>();

async function decode(file: Attachment, signal: AbortSignal, owner?: Pick<Item, 'channel_id' | 'thread_id'>): Promise<Track> {
  const OfflineCtor = getOfflineAudioContextCtor();
  if (!OfflineCtor) throw new AudioCapabilityError(WEB_AUDIO_UNAVAILABLE_PLAYBACK);
  const content = resolveApiUrl(file.preview_url || file.content_url);
  // Old hubs cached inline audio without Vary: Origin. Web Audio needs a CORS-readable response.
  const url = new URL(content, location.href).origin === location.origin ? content : withCorsParam(content);
  let response: Response;
  try {
    response = await fetch(url, { signal, headers: sameOriginAuthHeaders(url) });
  } catch (err) {
    if (signal.aborted) throw err;
    throw new AudioPlaybackError('network', 'Audio unavailable. Check your connection or source drive.', true);
  }
  if (!response.ok) throw new AudioPlaybackError('network', 'Audio unavailable. Check your connection or source drive.', true);
  const bytes = await response.arrayBuffer();
  const wave = bytes.byteLength >= 44 && new DataView(bytes).getUint32(8) === 0x57415645;
  const rate = file.sample_rate || (wave ? new DataView(bytes).getUint32(24, true) : 0);
  let decoder: OfflineAudioContext;
  try {
    decoder = new OfflineCtor(2, 1, rate >= 8000 && rate <= 96000 ? rate : 48000);
  } catch {
    throw new AudioCapabilityError(WEB_AUDIO_UNAVAILABLE_PLAYBACK);
  }
  let buffer: AudioBuffer;
  try {
    buffer = await decoder.decodeAudioData(bytes);
  } catch {
    throw new AudioPlaybackError('decode', 'This browser could not decode the audio file.', true);
  }
  signal.throwIfAborted();
  const track: Track = { itemId: file.item_id, channelId: owner?.channel_id, threadId: owner?.thread_id, buffer };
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

export function loadSample(file: Attachment, signal?: AbortSignal, owner?: Pick<Item, 'channel_id' | 'thread_id'>): Promise<Track> {
  signal?.throwIfAborted();
  const cached = decoded.get(file.id);
  if (cached) {
    if (owner) {
      cached.channelId = owner.channel_id;
      cached.threadId = owner.thread_id;
    }
    decoded.delete(file.id);
    decoded.set(file.id, cached);
    return Promise.resolve(cached);
  }
  let task = pending.get(file.id);
  if (!task) {
    const controller = new AbortController();
    const result = decode(file, controller.signal, owner).finally(() => {
      if (pending.get(file.id)?.controller === controller) pending.delete(file.id);
    });
    task = { itemId: file.item_id, channelId: owner?.channel_id, threadId: owner?.thread_id, result, controller, users: 0 };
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
  if (!webAudioSupport().supported) throw new AudioCapabilityError(WEB_AUDIO_UNAVAILABLE_ANALYSIS);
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

async function play(rawTarget: AudioTarget, seconds = 0, region?: NamedRegion) {
  const target: AudioTarget = { item: resolveItem(rawTarget.item), file: rawTarget.file };
  halt();
  const n = request;
  offset = seconds;
  audioPosition.set(seconds);
  update({
    current: target, region, playing: false, loading: true,
    error: undefined, errorKind: undefined, errorRetryable: false,
    duration: (target.file.duration_ms ?? 0) / 1000
  });
  try {
    if (!webAudioSupport().supported) throw new AudioCapabilityError(WEB_AUDIO_UNAVAILABLE_PLAYBACK);
    const ctx = audioContext();
    loading = new AbortController();
    const [ready] = await Promise.all([loadSample(target.file, loading.signal, target.item), ctx.resume()]);
    if (n !== request) return;
    loading = undefined;
    const duration = ready.buffer.duration;
    from = region ? region.start_ms / 1000 : 0;
    to = region ? Math.min(duration, region.end_ms / 1000) : duration;
    if (to <= from) throw new AudioPlaybackError('playback', 'The region is outside this recording.', false);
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
    const info = classifyAudioError(e, 'Could not play audio.');
    update({ playing: false, loading: false, error: info.message, errorKind: info.kind, errorRetryable: info.retryable });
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
  update({
    current: undefined, region: undefined, playing: false, loading: false,
    error: undefined, errorKind: undefined, errorRetryable: false, duration: 0
  });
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

function pin(slot: Slot, rawTarget: AudioTarget) {
  const target: AudioTarget = { item: resolveItem(rawTarget.item), file: rawTarget.file };
  const other = slot === 'a' ? 'b' : 'a';
  const value = preview[slot]?.file.id === target.file.id ? undefined : target;
  update({ [slot]: value, [other]: preview[other]?.file.id === target.file.id ? undefined : preview[other] });
  if (value && webAudioSupport().supported) void loadSample(target.file, undefined, target.item).catch(() => {});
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

function evictFile(fileId: string) {
  decoded.delete(fileId);
  const task = pending.get(fileId);
  if (task) {
    pending.delete(fileId);
    task.controller.abort();
  }
  audioAnalyses.update(all => {
    if (!(fileId in all)) return all;
    const next = { ...all };
    delete next[fileId];
    return next;
  });
}

function evictItem(itemId: string) {
  for (const [fileId, entry] of Array.from(decoded)) {
    if (entry.itemId === itemId) evictFile(fileId);
  }
  for (const [fileId, task] of Array.from(pending)) {
    if (task.itemId === itemId) evictFile(fileId);
  }
}

function evictContainer(filter: { channelId?: string | null; threadId?: string | null }) {
  for (const [fileId, entry] of Array.from(decoded)) {
    if (matchesAudioContainer({ channel_id: entry.channelId ?? '', thread_id: entry.threadId }, filter)) evictFile(fileId);
  }
  for (const [fileId, task] of Array.from(pending)) {
    if (matchesAudioContainer({ channel_id: task.channelId ?? '', thread_id: task.threadId }, filter)) evictFile(fileId);
  }
}

function currentSlots() {
  return { current: preview.current, a: preview.a, b: preview.b, editor: get(sampleEditor) };
}

function applyReconciled(result: AudioReconcileResult<EditorTarget>) {
  for (const fileId of result.removedFileIds) evictFile(fileId);
  if (result.currentRemoved) {
    halt();
    audioPosition.set(offset = 0);
    update({
      current: undefined, region: undefined, playing: false, loading: false,
      error: undefined, errorKind: undefined, errorRetryable: false, duration: 0,
      a: result.a, b: result.b
    });
  } else if (result.current !== preview.current || result.a !== preview.a || result.b !== preview.b) {
    update({ current: result.current, a: result.a, b: result.b });
  }
  if (result.editor !== get(sampleEditor)) sampleEditor.set(result.editor);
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
  for (const entry of decoded.values()) {
    if (entry.channelId) entry.channelId = index.resolveId(entry.channelId);
  }
  for (const task of pending.values()) {
    if (task.channelId) task.channelId = index.resolveId(task.channelId);
  }
  syncTargets(target => {
    const item = index.item(target.item);
    return item === target.item ? target : { ...target, item };
  });
}

function reconcileItem(itemId: string, source?: Item) {
  const resolved = source ? resolveItem(source) : undefined;
  if (!resolved) {
    evictItem(itemId);
  } else {
    const liveFiles = new Set(resolved.attachments?.map(att => att.id));
    for (const [fileId, entry] of Array.from(decoded)) {
      if (entry.itemId !== itemId) continue;
      if (!liveFiles.has(fileId)) evictFile(fileId);
      else {
        entry.channelId = resolved.channel_id;
        entry.threadId = resolved.thread_id;
      }
    }
    for (const [fileId, task] of Array.from(pending)) {
      if (task.itemId !== itemId) continue;
      if (!liveFiles.has(fileId)) evictFile(fileId);
      else {
        task.channelId = resolved.channel_id;
        task.threadId = resolved.thread_id;
      }
    }
  }
  applyReconciled(reconcileAudioSlotsForItem(currentSlots(), itemId, resolved));
}

function removeAttachment(attachmentId: string) {
  applyReconciled(reconcileAudioSlotsForAttachmentRemoval(currentSlots(), attachmentId));
}

function removeContainer(filter: { channelId?: string | null; threadId?: string | null }) {
  evictContainer(filter);
  applyReconciled(reconcileAudioSlotsForContainerRemoval(currentSlots(), filter));
}

function reconcileTrashPurge(
  entry?: Pick<TrashEntry, 'kind' | 'id'>,
  entries?: Pick<TrashEntry, 'kind' | 'id'>[]
) {
  const list = entry ? [entry] : entries ?? [];
  for (const row of list) {
    if (row.kind === 'item') reconcileItem(row.id);
    else removeAttachment(row.id);
  }
}

function reconcileAudioPage(rows: AudioTarget[], complete: boolean) {
  const normalized = rows.map(row => {
    const item = resolveItem(row.item);
    return item === row.item ? row : { ...row, item };
  });
  if (complete) {
    const present = new Set(normalized.map(row => row.file.id));
    for (const fileId of Array.from(decoded.keys())) {
      if (!present.has(fileId)) evictFile(fileId);
    }
    for (const fileId of Array.from(pending.keys())) {
      if (!present.has(fileId)) evictFile(fileId);
    }
  }
  applyReconciled(reconcileAudioSlotsForPage(currentSlots(), normalized, complete));
}

function trackedItems(): Item[] {
  const out: Item[] = [];
  for (const item of [preview.current?.item, preview.a?.item, preview.b?.item, get(sampleEditor)?.item]) {
    if (item) out.push(item);
  }
  return out;
}

function syncFilenames(item: Item) {
  reconcileItem(item.id, item);
}

export const audioEngine = {
  subscribe: store.subscribe,
  play,
  pause,
  toggle,
  close,
  setOption,
  setVolume,
  pin,
  compare,
  mount,
  syncChannels,
  syncFilenames,
  reconcileItem,
  removeAttachment,
  removeContainer,
  reconcileTrashPurge,
  reconcileAudioPage,
  trackedItems,
  resolveItem
};
