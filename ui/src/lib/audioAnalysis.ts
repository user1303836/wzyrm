import type { SampleSource } from './sampler/types.ts';
import { measureLevels, type Analysis } from './audioMetadata.ts';

function detectTempo({ left, right, sampleRate }: SampleSource) {
  const hop = Math.max(1, Math.round(sampleRate / 200));
  const hz = sampleRate / hop;
  const blocks = Math.min(Math.floor(left.length / hop), Math.floor(90 * hz));
  const onset = new Float32Array(blocks);
  let previous = 0, total = 0;
  for (let i = 0; i < blocks; i++) {
    let energy = 0;
    for (let j = i * hop; j < (i + 1) * hop; j++) {
      energy += left[j] ** 2 + (right ? right[j] ** 2 : 0);
    }
    const level = Math.sqrt(energy / hop);
    onset[i] = Math.max(0, level - previous);
    total += onset[i] ** 2;
    previous = level;
  }
  if (total < 1e-6) return;
  function correlation(lag: number) {
    let sum = 0;
    for (let i = lag; i < blocks; i++) sum += onset[i] * onset[i - lag];
    return sum / total;
  }
  let best = 0, score = 0.18;
  for (let i = Math.round(60 * hz / 200); i <= Math.min(hz, blocks / 2.2); ++i) {
    const value = correlation(i) + 0.5 * (correlation(i - 1) + correlation(i + 1));
    if (value > score) {
      score = value;
      best = i;
    }
  }
  if (!best) return;
  const a = correlation(best - 1), b = correlation(best), c = correlation(best + 1);
  const lag = best + (a === c ? 0 : 0.5 * (c - a) / Math.max(1e-8, 2 * b - a - c));
  return Math.round(60 * hz / lag);
}

// A small bank of note-frequency resonators on evenly spaced, Hann-windowed excerpts.
function detectKey({ left, right, sampleRate }: SampleSource) {
  const step = Math.max(1, Math.floor(sampleRate / 6000));
  const length = Math.min(2048, Math.floor(left.length / step));
  if (length < 512) return;
  const block = new Float32Array(length), chroma = new Float64Array(12);
  const count = Math.min(36, Math.floor(left.length / (step * length)));
  for (let window = 0; window < count; ++window) {
    const base = Math.floor(window * (left.length - length * step) / Math.max(1, count - 1));
    for (let i = 0; i < length; ++i) {
      let sum = 0;
      for (let j = base + i * step; j < base + (i + 1) * step; ++j) sum += left[j] + (right ? right[j] : 0);
      block[i] = sum / step * (0.5 - 0.5 * Math.cos(2 * Math.PI * i / length));
    }
    for (let note = 36; note <= 95; note++) {
      const freq = 440 * 2 ** ((note - 69) / 12);
      const coeff = 2 * Math.cos(2 * Math.PI * freq * step / sampleRate);
      let s1 = 0, s2 = 0;
      for (let i = 0; i < length; i++) {
        const s = block[i] + coeff * s1 - s2;
        s2 = s1;
        s1 = s;
      }
      chroma[note % 12] += Math.sqrt(Math.max(0, s1 * s1 + s2 * s2 - coeff * s1 * s2));
    }
  }
  const total = chroma.reduce((a, b) => a + b, 0);
  if (total <= 0) return;
  const names = ['C', 'C#', 'D', 'Eb', 'E', 'F', 'F#', 'G', 'Ab', 'A', 'Bb', 'B'];
  let best = 0, second = 0, key = '';
  for (let root = 0; root < 12; ++root) {
    for (const third of [3, 4]) {
      const score = (chroma[root] + 0.78 * chroma[(root + third) % 12] + 0.85 * chroma[(root + 7) % 12]) / total;
      if (score > best) {
        second = best;
        best = score;
        key = names[root] + (third === 3 ? 'm' : '');
      } else second = Math.max(second, score);
    }
  }
  return best > 0.33 && best - second > 0.025 ? key : undefined;
}

export function analyzeAudio(source: SampleSource): Analysis {
  return { ...measureLevels(source.left, source.right), bpm: detectTempo(source), key: detectKey(source) };
}
