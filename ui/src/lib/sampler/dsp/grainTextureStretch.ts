import type { SampleSource, VoiceSettings } from '../types.ts';
import type { StretchProcessor } from './registry.ts';

export function createGrainTextureStretch(source: SampleSource, outputRate: number): StretchProcessor {
  const left = source.left, right = source.right ?? left;
  const heads = new Float64Array(16), ages = new Float64Array(16);
  const ratio = source.sampleRate / outputRate;
  const smooth = 1 - Math.exp(-1 / (0.005 * outputRate));
  let start = 0, last = left.length - 1, enabled = false;
  let hop = 1, next = -1, slot = 0;
  let seed = 1, flux = 0, phaseOffset = 0, dryPower = 0, mixPower = 0;

  function configure(p: VoiceSettings) {
    start = p.start;
    last = p.end - 1;
    enabled = p.stretch;
    flux = p.flux;
    const wanted = Math.round(p.grainSizeMs * outputRate / 4000);
    // Leave room for overlapping starts even when the entire trim is shorter than one grain.
    const size = Math.max(1, Math.min(wanted, Math.floor((last - start) / (6 * p.pitchRatio * ratio))));
    // Preserve window phases when the grain size changes during playback.
    if (size !== hop) {
      for (let i = 0; i < ages.length; i++) ages[i] *= size / hop;
      if (next > 0) next = Math.round(next * size / hop);
      hop = size;
    }
  }

  function reset(position: number) {
    // Start with a full Hann overlap, including the very first transient.
    ages.fill(4 * hop);
    for (let i = 0; i < 4; i++) {
      ages[i] = (3 - i) * hop;
      heads[i] = position;
    }
    next = hop;
    slot = 4;
    seed = (0x9e3779b9 ^ Math.floor(position)) || 1;
    phaseOffset = dryPower = mixPower = 0;
  }

  function random() {
    seed ^= seed << 13;
    seed ^= seed >>> 17;
    seed ^= seed << 5;
    return seed / 2147483648;
  }

  function reflect(pos: number) {
    if (pos >= start && pos <= last) return pos;
    const width = last - start;
    if (!width) return start;
    const x = Math.abs(pos - start) % (2 * width);
    return start + (x > width ? 2 * width - x : x);
  }

  const finite = Number.isFinite;
  function sample(channel: Float32Array, index: number) {
    const value = channel[index];
    return finite(value) ? value : 0;
  }

  function cubic(samples: Float32Array, pos: number) {
    const i = Math.floor(pos), t = pos - i, b = sample(samples, i);
    if (!t) return b;
    const a = sample(samples, Math.max(start, i - 1)), c = sample(samples, Math.min(last, i + 1));
    const d = sample(samples, Math.min(last, i + 2));
    return b + 0.5 * t * (c - a + t * (2 * a - 5 * b + 4 * c - d + t * (3 * (b - c) + d - a)));
  }

  function distance(a: number, b: number, stride: number, limit = Infinity) {
    let cost = 0;
    for (let k = 0; k < 10 && cost < limit; k++) {
      const l = sample(left, a) - sample(left, b), r = sample(right, a) - sample(right, b);
      cost += l * l + r * r;
      // Stagger the taps so a periodic tone can't land on the same phase at every tap.
      const step = stride - (k & 1);
      a += step;
      b += step;
    }
    return cost;
  }

  // A bounded stereo waveform match keeps periodic sources in tune between launches.
  function align(target: number, upper: number, jitter: number) {
    const ref = reflect(heads[(slot + heads.length - 1) % heads.length] - phaseOffset);
    phaseOffset = 0;
    const base = Math.floor(ref);
    const radius = Math.min(source.sampleRate * 0.03, 2 * hop * ratio);
    const lo = Math.max(start, Math.ceil(target - radius)), hi = Math.floor(Math.min(upper, target + radius));
    const stride = Math.min(Math.round(source.sampleRate / 8000), Math.floor((last - Math.max(base, hi) - 1) / 9));
    if (stride < 1 || hi <= lo) return target;
    let energy = 0;
    for (let k = 0, i = base; k < 10; k++) {
      const l = sample(left, i), r = sample(right, i);
      energy += l * l + r * r;
      i += stride - (k & 1);
    }
    const slope = distance(base, base + 1, stride);
    if (!slope) return Math.min(upper, Math.round(target));
    let best = lo, score = Infinity;
    for (let i = lo; i <= hi; i++) {
      const cost = distance(base, i, stride, score) + Math.abs(i - target) * energy * 1e-6;
      if (cost < score) {
        best = i;
        score = cost;
      }
    }
    // Fractional alignment is unreliable for weak matches and steep, high-frequency waves.
    if (score > energy * 0.01 || slope > energy * 1.5) return best;
    let offset = ref - base;
    if (best > lo && best < hi) {
      const a = distance(base, best - 1, stride), b = distance(base, best, stride), c = distance(base, best + 1, stride);
      const curvature = a - 2 * b + c;
      if (curvature > 0) offset += Math.min(0.5, Math.max(-0.5, (a - c) / (2 * curvature)));
    }
    // Keep some phase spread without accumulating detune or cancelling high notes.
    const aligned = Math.min(upper, Math.max(start, best + offset));
    const spread = Math.min(source.sampleRate * 0.00035, 0.75 * Math.sqrt(energy / slope));
    const pos = Math.min(upper, Math.max(start, aligned + jitter * spread));
    phaseOffset = pos - aligned;
    return pos;
  }

  function launch(timeline: number, readStep: number, timelineStep: number) {
    const remaining = Math.max(0, (last - timeline) / timelineStep);
    const upper = Math.max(start, last - readStep * Math.min(remaining, 4 * hop - 1));
    const jitter = flux * random();
    const center = timeline + (timelineStep - readStep + jitter * ratio) * (2 * hop);
    const target = Math.min(upper, Math.max(start, center));
    if (!flux && readStep === timelineStep) {
      phaseOffset = 0;
      heads[slot] = timeline;
    } else heads[slot] = align(target, upper, jitter);
    ages[slot] = 0;
    slot = (slot + 1) % heads.length;
    next = Math.max(1, Math.round(hop * (1 + 0.4 * flux * random())));
  }

  function read(timeline: number, readStep: number, timelineStep: number) {
    if (!enabled) {
      const pos = Math.min(last, timeline);
      state.left = cubic(left, pos);
      state.right = left === right ? state.left : cubic(right, pos);
      next = -1;
      return;
    }
    if (next < 0) reset(timeline);
    if (!next) launch(timeline, readStep, timelineStep);
    next--;
    let l = 0, r = 0, sum = 0, power = 0, energy = 0;
    for (let i = 0; i < heads.length; i++) {
      if (ages[i] >= 4 * hop) continue;
      const w = 0.5 - 0.5 * Math.cos(Math.PI * ages[i] / (2 * hop));
      const pos = reflect(heads[i]);
      const a = cubic(left, pos), b = left === right ? a : cubic(right, pos);
      l += w * a;
      r += w * b;
      sum += w;
      power += w * w;
      energy += w * (a * a + b * b);
      heads[i] += readStep;
      ages[i]++;
    }
    l /= sum;
    r /= sum;
    // One stereo gain interpolates between coherent and equal-power overlap.
    dryPower += smooth * (energy / sum - dryPower);
    mixPower += smooth * (l * l + r * r - mixPower);
    let gain = Math.sqrt(Math.min(sum * sum / power, (dryPower + 1e-12) / (mixPower + 1e-12)));
    const peak = Math.max(Math.abs(l), Math.abs(r));
    const knee = Math.min(1, Math.max(0.9, peak));
    if (peak * gain > knee) {
      const room = 1 - knee;
      gain = (1 - room * room / (peak * gain - knee + room)) / peak;
    }
    state.left = l * gain;
    state.right = r * gain;
  }

  const state = { left: 0, right: 0, configure, reset, read };
  return state;
}
