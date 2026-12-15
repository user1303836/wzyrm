import type { SampleSource, SamplerPatch, VoiceSettings } from '../types.ts';
import { compilePatch } from '../types.ts';
import { createEnvelope, envelope } from './envelope.ts';
import { getTimeStretchAlgorithm, type StretchProcessor } from './registry.ts';

export function createVoice(kernel: StretchProcessor, env: ReturnType<typeof createEnvelope>,
  sourceRate: number, outputRate: number, initial: VoiceSettings) {
  const ratio = sourceRate / outputRate;
  const slew = 1 - Math.exp(-1 / (outputRate * 0.005));
  let p = initial, pitch = p.pitchRatio, gain = p.gain;
  let cursor = p.start, remaining = p.outputFrames, age = 0, off = Infinity, gated = false;
  let leftPeak = 0, rightPeak = 0, leftEnergy = 0, rightEnergy = 0, measured = 0;
  const status = new Float64Array(6);
  kernel.configure(p);

  function configure(settings: VoiceSettings) {
    const retime = settings.start !== p.start || settings.end !== p.end || settings.stretchRatio !== p.stretchRatio;
    p = settings;
    kernel.configure(p);
    if (cursor < p.start || cursor >= p.end) {
      cursor = p.start;
      remaining = p.outputFrames;
      kernel.reset(cursor);
    } else if (retime) {
      remaining = Math.max(1, Math.round((p.end - cursor) * p.stretchRatio * (outputRate / sourceRate)));
    }
  }

  function trigger(hold: boolean, offsetSec = 0) {
    pitch = p.pitchRatio;
    gain = p.gain;
    gated = hold;
    off = Infinity;
    age = Number.isFinite(offsetSec) ? Math.min(p.outputFrames - 1, Math.max(0, Math.round(offsetSec * outputRate))) : 0;
    remaining = p.outputFrames - age;
    cursor = Math.max(p.start, Math.min(p.end - 1, p.start + age * ratio / p.stretchRatio));
    kernel.reset(cursor);
    state.playing = true;
  }

  function release() {
    if (gated && off === Infinity) off = age / outputRate;
  }

  function stop() {
    state.playing = false;
  }

  function measure() {
    status[0] = state.playing ? 1 : 0;
    status[1] = cursor / sourceRate;
    status[2] = leftPeak;
    status[3] = rightPeak;
    status[4] = Math.sqrt(leftEnergy / Math.max(1, measured));
    status[5] = Math.sqrt(rightEnergy / Math.max(1, measured));
    leftPeak = rightPeak = leftEnergy = rightEnergy = measured = 0;
    return status;
  }

  function renderBlock(left: Float32Array, right: Float32Array, count: number) {
    let i = 0;
    for (; i < count && state.playing; i++) {
      if (gated && age / outputRate >= off + p.releaseSec) {
        stop();
        break;
      }
      if (gain !== p.gain) gain = Math.abs(gain - p.gain) < 1e-9 ? p.gain : gain + slew * (p.gain - gain);
      const gliding = !p.stretch && pitch !== p.pitchRatio;
      if (pitch !== p.pitchRatio) pitch = Math.abs(pitch - p.pitchRatio) < 1e-9 ? p.pitchRatio : pitch + slew * (p.pitchRatio - pitch);
      const readStep = pitch * ratio, timelineStep = p.stretch ? ratio / p.stretchRatio : readStep;
      const t = (cursor - p.start) * p.stretchRatio / sourceRate;
      kernel.read(cursor, readStep, timelineStep);
      const level = env.gainAt(p, t, gated ? age / outputRate : t, gated ? off : p.duration - p.releaseSec, gain);
      const l = kernel.left * level, r = kernel.right * level;
      left[i] = l;
      right[i] = r;
      leftEnergy += l * l;
      rightEnergy += r * r;
      leftPeak = Math.max(leftPeak, Math.abs(l));
      rightPeak = Math.max(rightPeak, Math.abs(r));
      age++;
      cursor += timelineStep;
      // Count whole output frames so fractional-rate rounding is identical to the WAV.
      remaining = gliding ? Math.round((p.end - cursor) / timelineStep) : remaining - 1;
      if (remaining <= 0) {
        if (p.loop || gated) {
          cursor = p.start;
          remaining = p.outputFrames;
          kernel.reset(cursor);
        } else stop();
      }
    }
    measured += i;
    for (let k = i; k < count; k++) {
      left[k] = 0;
      right[k] = 0;
    }
    return i;
  }

  const state = { playing: false, configure, trigger, release, stop, renderBlock, measure };
  return state;
}

export function samplerVoice(source: SampleSource, patch: SamplerPatch, outputRate = source.sampleRate) {
  const settings = compilePatch(patch, source.left.length, source.sampleRate, outputRate);
  const processor = getTimeStretchAlgorithm(settings.algorithm).create(source, outputRate);
  return createVoice(processor, envelope, source.sampleRate, outputRate, settings);
}
