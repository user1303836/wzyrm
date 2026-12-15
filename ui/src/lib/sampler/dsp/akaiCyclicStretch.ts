import type { SampleSource, VoiceSettings } from '../types.ts';
import type { StretchProcessor } from './registry.ts';

export function createAkaiCyclicStretch(source: SampleSource, outputRate: number): StretchProcessor {
  const left = source.left, right = source.right ?? left;
  const radius = Math.min(384, Math.round(source.sampleRate * 0.004));
  let start = 0, last = left.length - 1;
  let headA = 0, headB = 0, age = 0, blend = 0;
  let cycle = 0, overlap = 0;

  function configure(p: VoiceSettings) {
    start = p.start;
    last = p.end - 1;
    const step = p.pitchRatio * source.sampleRate / outputRate;
    cycle = Math.max(2, Math.min(Math.round(p.cycleMs * outputRate / 1000), Math.floor((last - start) / step) + 1));
    overlap = Math.max(1, Math.round(cycle * p.crossfadeRatio));
    headA = Math.min(last, Math.max(start, headA));
    headB = Math.min(last, Math.max(start, headB));
  }

  function reset(position: number) {
    headA = position;
    age = blend = 0;
  }

  const finite = Number.isFinite;
  function sample(channel: Float32Array, index: number) {
    const value = channel[index];
    return finite(value) ? value : 0;
  }

  function cubic(samples: Float32Array, pos: number) {
    const i = Math.floor(pos);
    const t = pos - i;
    const b = sample(samples, i);
    if (t === 0) return b;
    const a = sample(samples, Math.max(start, i - 1)), c = sample(samples, Math.min(last, i + 1));
    const d = sample(samples, Math.min(last, i + 2));
    return b + 0.5 * t * (c - a + t * (2 * a - 5 * b + 4 * c - d + t * (3 * (b - c) + d - a)));
  }

  function mono(i: number) {
    return (sample(left, i) + sample(right, i)) * 0.5;
  }

  function distance(a: number, b: number, stride: number) {
    let cost = 0;
    for (let n = 0; n < 12; n++) {
      const i = Math.min(last, Math.floor(a)), j = Math.min(last, Math.floor(b));
      const x = mono(i), y = mono(j);
      const dx = mono(Math.min(last, i + 1)) - x, dy = mono(Math.min(last, j + 1)) - y;
      cost += Math.abs(x + (a - i) * dx - y - (b - j) * dy);
      a += stride;
      b += stride;
    }
    return cost;
  }

  // Align the incoming mono crossing to the outgoing one, preserving the fractional offset.
  // Reserve enough source for the entire new cycle, even near the tail at high pitch.
  function splice(timeline: number, step: number) {
    const upper = Math.max(start, last - (cycle - 1) * step);
    const target = Math.min(upper, Math.max(start, timeline));
    const lo = Math.max(start, target - radius), hi = Math.min(upper, target + radius);
    const stride = Math.max(1, Math.min(8, step * overlap / 12));
    let best = target, score = distance(headA, target, stride);
    const base = Math.floor(headA);
    let offset = 0, direction = 0;
    for (let i = base; i < Math.min(last, base + radius); ++i) {
      const x = mono(i), y = mono(i + 1);
      if ((x <= 0 && y > 0) || (x >= 0 && y < 0)) {
        offset = i + x / (x - y) - headA;
        direction = y > x ? 1 : -1;
        break;
      }
    }
    let candidates = 0;
    if (direction) {
      const stop = Math.min(last, hi + offset);
      for (let i = Math.max(start, Math.floor(lo + offset)); i < stop && candidates < 48; i++) {
        const x = mono(i), y = mono(i + 1);
        if (direction * x > 0 || direction * y <= 0) continue;
        const pos = i + x / (x - y) - offset;
        if (pos < lo || pos > hi) continue;
        candidates++;
        const cost = distance(headA, pos, stride) + 0.000001 * Math.abs(pos - target);
        if (cost < score) {
          score = cost;
          best = pos;
        }
      }
    }
    if (!candidates) {
      const inc = Math.max(1, Math.ceil((hi - lo) / 48));
      for (let pos = lo; pos <= hi; pos += inc) {
        const cost = distance(headA, pos, stride);
        if (cost < score) {
          score = cost;
          best = pos;
        }
      }
    }
    return best;
  }

  function read(timeline: number, readStep: number, timelineStep: number) {
    const cyclic = Math.abs(readStep - timelineStep) > 1e-9;
    if (!cyclic) {
      headA = Math.min(last, Math.max(start, timeline));
      blend = age = 0;
    } else if (!blend && age >= cycle - overlap) {
      headB = splice(timeline, readStep);
      blend = 1;
    }

    const l = cubic(left, headA), r = left === right ? l : cubic(right, headA);
    headA = Math.min(last, headA + readStep);
    age++;
    if (blend) {
      const w = 0.5 - 0.5 * Math.cos(Math.PI * Math.min(1, blend / overlap));
      const l2 = cubic(left, headB), r2 = left === right ? l2 : cubic(right, headB);
      state.left = l + w * (l2 - l);
      state.right = r + w * (r2 - r);
      headB = Math.min(last, headB + readStep);
      if (blend >= overlap) {
        headA = headB;
        age = blend;
        blend = 0;
      } else blend++;
    } else {
      state.left = l;
      state.right = r;
    }
  }

  const state = { left: 0, right: 0, configure, reset, read };
  return state;
}
