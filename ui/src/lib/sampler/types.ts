export type Envelope = Readonly<{
  attackSec: number;
  decaySec: number;
  sustain: number;
  releaseSec: number;
  attackCurve: number;
  decayCurve: number;
  releaseCurve: number;
}>;

export type SamplerPatch = Readonly<{
  startSec: number;
  endSec: number;
  fadeInSec: number;
  fadeOutSec: number;
  adsr: Envelope;
  volumeDb: number;
  transposeSemitones: number;
  detuneCents: number;
  timestretch: Readonly<{
    enabled: boolean;
    algorithm: string;
    stretchRatio: number;
    cycleMs: number;
    crossfadeRatio: number;
    grainSizeMs?: number;
    flux?: number;
  }>;
  loop: boolean;
}>;

type NormalizedPatch = SamplerPatch & { readonly timestretch: Required<SamplerPatch['timestretch']> };

export interface SampleSource {
  left: Float32Array;
  right?: Float32Array;
  sampleRate: number;
}

export type VoiceSettings = Envelope & Readonly<{
  start: number;
  end: number;
  fadeInSec: number;
  fadeOutSec: number;
  gain: number;
  pitchRatio: number;
  stretchRatio: number;
  stretch: boolean;
  algorithm: string;
  cycleMs: number;
  crossfadeRatio: number;
  grainSizeMs: number;
  flux: number;
  duration: number;
  outputFrames: number;
  loop: boolean;
}>;

export function defaultPatch(duration: number): NormalizedPatch {
  return {
    startSec: 0, endSec: duration, fadeInSec: 0, fadeOutSec: 0,
    adsr: { attackSec: 0, decaySec: 0, sustain: 1, releaseSec: 0, attackCurve: 0, decayCurve: 0, releaseCurve: 0 },
    volumeDb: 0, transposeSemitones: 0, detuneCents: 0,
    timestretch: {
      enabled: false, algorithm: 'akai-s950', stretchRatio: 1,
      cycleMs: 35, crossfadeRatio: 0.25, grainSizeMs: 65, flux: 0.25
    },
    loop: false
  };
}

export function limit(x: number | undefined, min: number, max: number, fallback = min) {
  return x !== undefined && Number.isFinite(x) ? Math.min(max, Math.max(min, x)) : fallback;
}

export function pitchRatio(p: SamplerPatch): number {
  return 2 ** ((p.transposeSemitones + p.detuneCents / 100) / 12);
}

export function timeScale(p: SamplerPatch): number {
  return p.timestretch.enabled ? p.timestretch.stretchRatio : 1 / pitchRatio(p);
}

// Stored patches cross the hub boundary. Clamp all fields and keep trim points on source frames.
export function normalizePatch(p: SamplerPatch, frames: number, rate: number): NormalizedPatch {
  if (!Number.isSafeInteger(frames) || frames < 1) throw new Error('This clip is empty.');
  if (!Number.isFinite(rate) || rate <= 0) throw new Error('Invalid sample rate.');
  const a = p.adsr, t = p.timestretch;
  const start = Math.round(limit(p.startSec * rate, 0, frames - 1));
  const end = Math.round(limit(p.endSec * rate, start + 1, frames, frames));
  const transposeSemitones = limit(p.transposeSemitones, -24, 24, 0);
  const detuneCents = limit(p.detuneCents, -100, 100, 0);
  const stretchRatio = limit(t?.stretchRatio, 0.25, 4, 1);
  const duration = (end - start) / rate * (t?.enabled === true ? stretchRatio : 2 ** (-(transposeSemitones + detuneCents / 100) / 12));
  const attackSec = limit(a?.attackSec, 0, duration);
  const decaySec = limit(a?.decaySec, 0, duration - attackSec);
  return {
    startSec: start / rate, endSec: end / rate,
    fadeInSec: limit(p.fadeInSec, 0, duration), fadeOutSec: limit(p.fadeOutSec, 0, duration),
    adsr: {
      attackSec, decaySec, sustain: limit(a?.sustain, 0, 1, 1),
      releaseSec: limit(a?.releaseSec, 0, Math.max(0, duration - attackSec - decaySec)),
      attackCurve: limit(a?.attackCurve, -1, 1, 0),
      decayCurve: limit(a?.decayCurve, -1, 1, 0),
      releaseCurve: limit(a?.releaseCurve, -1, 1, 0)
    },
    volumeDb: limit(p.volumeDb, -48, 12, 0), transposeSemitones, detuneCents,
    timestretch: {
      enabled: t?.enabled === true, algorithm: typeof t?.algorithm === 'string' ? t.algorithm : 'akai-s950',
      stretchRatio, cycleMs: limit(t?.cycleMs, 5, 100, 35),
      crossfadeRatio: limit(t?.crossfadeRatio, 0.05, 0.5, 0.25),
      grainSizeMs: limit(t?.grainSizeMs, 5, 260, 65), flux: limit(t?.flux, 0, 1, 0.25)
    },
    loop: p.loop === true
  };
}

export function compilePatch(patch: SamplerPatch, frames: number, rate: number, outputRate = rate): VoiceSettings {
  if (!Number.isFinite(outputRate) || outputRate <= 0) throw new Error('Invalid output sample rate.');
  const p = normalizePatch(patch, frames, rate);
  const start = Math.round(p.startSec * rate), end = Math.round(p.endSec * rate);
  const length = (end - start) * timeScale(p);
  return {
    ...p.adsr, start, end, fadeInSec: p.fadeInSec, fadeOutSec: p.fadeOutSec,
    gain: 10 ** (p.volumeDb / 20), pitchRatio: pitchRatio(p), stretchRatio: timeScale(p),
    stretch: p.timestretch.enabled, algorithm: p.timestretch.algorithm,
    cycleMs: p.timestretch.cycleMs, crossfadeRatio: p.timestretch.crossfadeRatio,
    grainSizeMs: p.timestretch.grainSizeMs, flux: p.timestretch.flux,
    duration: length / rate, outputFrames: Math.max(1, Math.round(length * (outputRate / rate))), loop: p.loop
  };
}
