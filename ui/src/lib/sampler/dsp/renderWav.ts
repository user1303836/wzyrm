import { compilePatch, type SampleSource, type SamplerPatch } from '../types.ts';
import { samplerVoice } from './voice.ts';

export type PcmDepth = 16 | 24;

export function renderedFrames(source: SampleSource, patch: SamplerPatch, rate = source.sampleRate) {
  return compilePatch(patch, source.left.length, source.sampleRate, rate).outputFrames;
}

export function createWavRenderer(source: SampleSource, patch: SamplerPatch, bits: PcmDepth, rate = source.sampleRate) {
  const frames = renderedFrames(source, patch, rate);
  const frameBytes = bits / 4, bytes = frames * frameBytes;
  if (bytes > 0xffffffff - 36) throw new Error('This selection exceeds the WAV size limit. Trim it or reduce stretch.');
  function header(view: DataView) {
    view.setUint32(0, 0x52494646); // RIFF
    view.setUint32(4, bytes + 36, true);
    view.setUint32(8, 0x57415645); // WAVE
    view.setUint32(12, 0x666d7420); // fmt
    view.setUint32(16, 16, true);
    view.setUint16(20, 1, true);
    view.setUint16(22, 2, true);
    view.setUint32(24, rate, true);
    view.setUint32(28, rate * frameBytes, true);
    view.setUint16(32, frameBytes, true);
    view.setUint16(34, bits, true);
    view.setUint32(36, 0x64617461); // data
    view.setUint32(40, bytes, true);
  }

  const voice = samplerVoice(source, { ...patch, loop: false }, rate);
  const left = new Float32Array(128), right = new Float32Array(128);
  const scale = 2 ** (bits - 1);
  let at = 0;
  voice.trigger(false);

  function render(maxFrames = frames, observe?: (l: Float32Array, r: Float32Array, count: number) => void) {
    const end = Math.min(at + maxFrames, frames);
    let offset = at ? 0 : 44;
    const buffer = new ArrayBuffer(offset + (end - at) * frameBytes);
    const view = new DataView(buffer);
    if (!at) header(view);

    function pcm(value: number) {
      const n = Math.max(-scale, Math.min(scale - 1, Math.round(value * scale)));
      view.setInt16(offset, n, true);
      offset += 2;
      if (bits === 24) view.setInt8(offset++, n >> 16);
    }

    while (at < end) {
      const count = Math.min(left.length, end - at);
      voice.renderBlock(left, right, count);
      observe?.(left, right, count);
      for (let i = 0; i < count; ++i) {
        pcm(left[i]);
        pcm(right[i]);
      }
      at += count;
    }
    return buffer;
  }
  return { frames, render };
}

export function renderWav(source: SampleSource, patch: SamplerPatch, bits: PcmDepth = 24, rate = source.sampleRate): ArrayBuffer {
  return createWavRenderer(source, patch, bits, rate).render();
}
