import type { PcmDepth } from './dsp/renderWav.ts';
import type { SampleSource } from './types.ts';

export type PeakLevel = { step: number; data: Float32Array };
export type Pyramid = PeakLevel[];

export type RenderedWave = { wav: Blob; bits: PcmDepth; frames: number; pyramid: Pyramid };

export function buildPyramid({ left, right = left, sampleRate }: SampleSource): Pyramid {
  const builder = peakBuilder(left.length, sampleRate);
  builder.write(left, right, left.length);
  return builder.finish();
}

// Store extrema and stereo mean-square, low-band and high-band energy. Keep even a
// four-times stretched 96 kHz recording below 20 MiB per pyramid.
export function peakBuilder(frames: number, sampleRate: number) {
  let step = 32;
  while (frames / step > 500000) step *= 2;
  const first = new Float32Array(Math.ceil(frames / step) * 5);
  const low = 1 - Math.exp(-2 * Math.PI * 220 / sampleRate);
  const high = 1 - Math.exp(-2 * Math.PI * 4200 / sampleRate);
  let lowL = 0, lowR = 0, midL = 0, midR = 0;
  let min = Infinity, max = -Infinity, sq = 0, bass = 0, treble = 0;
  let n = 0, k = 0, total = 0;

  function write(left: Float32Array, right: Float32Array, count: number) {
    for (let j = 0; j < count; ++j) {
      const l = Number.isFinite(left[j]) ? left[j] : 0;
      const r = Number.isFinite(right[j]) ? right[j] : 0;
      min = Math.min(min, l, r);
      max = Math.max(max, l, r);
      sq += l * l + r * r;
      lowL += low * (l - lowL);
      lowR += low * (r - lowR);
      midL += high * (l - midL);
      midR += high * (r - midR);
      bass += lowL * lowL + lowR * lowR;
      treble += (l - midL) ** 2 + (r - midR) ** 2;
      total++;
      if (++n === step || total === frames) {
        first[k++] = min;
        first[k++] = max;
        first[k++] = sq / (2 * n);
        first[k++] = bass / (2 * n);
        first[k++] = treble / (2 * n);
        n = sq = bass = treble = 0;
        min = Infinity;
        max = -Infinity;
      }
    }
  }

  return { write, finish: () => reducePeaks(first, step, frames) };
}

function reducePeaks(first: Float32Array, step: number, frames: number): Pyramid {
  const levels = [{ step, data: first }];
  let prev = first, span = step;
  while (prev.length > 5) {
    const data = new Float32Array(Math.ceil(prev.length / 10) * 5);
    for (let k = 0; k < data.length; k += 5) {
      const i = k * 2, j = i + 5;
      if (j >= prev.length) {
        data.set(prev.subarray(i), k);
        break;
      }
      data[k] = Math.min(prev[i], prev[j]);
      data[k + 1] = Math.max(prev[i + 1], prev[j + 1]);
      const tail = Math.min(span, frames - j / 5 * span);
      for (let c = 2; c < 5; ++c) data[k + c] = (prev[i + c] * span + prev[j + c] * tail) / (span + tail);
    }
    span *= 2;
    levels.push({ step: span, data });
    prev = data;
  }
  return levels;
}

// Read only the visible PCM when a single peak bucket covers more than a pixel.
export async function readWindow(rendered: RenderedWave, begin: number, end: number) {
  const { wav, bits, frames } = rendered;
  const stride = bits / 4;
  const offset = Math.max(0, Math.floor(begin) - 2);
  const length = Math.max(0, Math.min(frames, Math.ceil(end) + 2) - offset);
  const left = new Float32Array(length), right = new Float32Array(length);
  const bytes = await wav.slice(44 + offset * stride, 44 + (offset + length) * stride).arrayBuffer();
  const view = new DataView(bytes);
  const sample = (i: number) => bits === 16 ? view.getInt16(i, true) / 32768
    : (view.getUint16(i, true) + (view.getInt8(i + 2) << 16)) / 8388608;
  for (let i = 0; i < length; ++i) {
    left[i] = sample(i * stride);
    right[i] = sample(i * stride + stride / 2);
  }
  return { left, right, offset };
}

export function nearestZero({ left, right = left, sampleRate }: SampleSource, frame: number) {
  if (frame <= 0 || frame >= left.length) return frame;
  const radius = Math.round(sampleRate * 0.005);
  for (let d = 0; d <= radius; ++d) {
    for (const i of [frame - d, frame + d]) {
      if (i <= 0 || i >= left.length) continue;
      const a = left[i - 1] + right[i - 1], b = left[i] + right[i];
      if (a * b <= 0) return Math.abs(b) <= Math.abs(a) ? i : i - 1;
    }
  }
  return frame;
}
