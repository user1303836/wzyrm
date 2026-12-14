import type { Envelope, VoiceSettings } from '../types.ts';

// Keep DSP factories self-contained. The worklet loads these same functions from the build.
export function createEnvelope() {
  function curve(x: number, tension: number): number {
    if (x <= 0) return 0;
    if (x >= 1) return 1;
    if (tension === 0) return x;
    return x / (x + (1 - x) * 2 ** (-4 * tension));
  }

  function held(a: Envelope, t: number): number {
    if (t < a.attackSec) return curve(t / a.attackSec, a.attackCurve);
    if (t < a.attackSec + a.decaySec) {
      return 1 - (1 - a.sustain) * curve((t - a.attackSec) / a.decaySec, a.decayCurve);
    }
    return a.sustain;
  }

  function adsr(a: Envelope, t: number, gateOff: number): number {
    if (t < gateOff) return held(a, t);
    if (t >= gateOff + a.releaseSec) return 0;
    return held(a, gateOff) * (1 - curve((t - gateOff) / a.releaseSec, a.releaseCurve));
  }

  function fade(p: VoiceSettings, t: number): number {
    if (t < 0 || t > p.duration) return 0;
    const up = t < p.fadeInSec ? t / p.fadeInSec : 1;
    const down = t > p.duration - p.fadeOutSec ? (p.duration - t) / p.fadeOutSec : 1;
    return up * down;
  }

  function gainAt(p: VoiceSettings, t: number, age = t, gateOff = p.duration - p.releaseSec, gain = p.gain): number {
    return gain * fade(p, t) * adsr(p, age, gateOff);
  }

  return { curve, adsr, fade, gainAt };
}

export const envelope = createEnvelope();
