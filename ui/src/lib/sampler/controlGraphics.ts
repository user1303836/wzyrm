import { envelope } from './dsp/envelope.ts';
import type { VoiceSettings } from './types.ts';

export function curvePoints(tension: number, x: number, y: number, width: number, rise: number) {
  const count = tension && rise && width ? 32 : 1;
  const points = [];
  for (let i = 0; i <= count; i++) {
    const t = i / count;
    points.push((x + t * width).toFixed(2) + ',' + (y - rise * envelope.curve(t, tension)).toFixed(2));
  }
  return points.join(' ');
}

export function envelopePoints(p: VoiceSettings) {
  const a = 100 * p.attackSec / p.duration;
  const d = 100 * p.decaySec / p.duration;
  const r = 100 * p.releaseSec / p.duration;
  const sustain = 16 * p.sustain;
  return [
    curvePoints(p.attackCurve, 0, 16, a, 16),
    curvePoints(p.decayCurve, a, 0, d, sustain - 16),
    curvePoints(p.releaseCurve, 100 - r, 16 - sustain, r, -sustain)
  ].join(' ');
}
