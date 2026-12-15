import { limit } from './types.ts';

export function controlValue(value: number | undefined, min: number, max: number, step?: number) {
  if (value === undefined || !Number.isFinite(value)) return;
  const ticks = step && 1 / step;
  return limit(ticks ? Math.round(value * ticks) / ticks : value, min, max);
}

type Scroll = Pick<WheelEvent, 'deltaY' | 'deltaX' | 'deltaMode' | 'shiftKey' | 'timeStamp'>;

export function parameterWheel() {
  const threshold = 28;
  let pixels = 0, last = 0, fine = false;
  return (e: Scroll, step: number, wheelStep = step) => {
    // Some browsers route Shift+wheel onto the horizontal axis.
    const delta = e.deltaY || (e.shiftKey ? e.deltaX : 0);
    if (!delta) return 0;
    if (e.timeStamp - last > 180 || pixels * delta < 0 || e.shiftKey !== fine) pixels = 0;
    last = e.timeStamp;
    fine = e.shiftKey;
    const dy = e.deltaMode === 0 ? delta : delta * threshold;
    pixels += dy;
    if (Math.abs(pixels) < threshold) return 0;
    const direction = Math.sign(pixels);
    pixels = Math.abs(dy) >= threshold ? 0 : pixels - direction * threshold;
    return -direction * (fine ? step : wheelStep);
  };
}

export type ControlScale = 'linear' | 'bipolar' | 'ratio' | 'time';

// Keep 0 dB at noon even with unequal headroom. Stretch travels in octaves of duration.
export function controlPosition(value: number, min: number, max: number, scale: ControlScale = 'linear') {
  if (max <= min) return 0;
  const v = limit(value, min, max);
  if (scale === 'bipolar') return 0.5 + v / (2 * (v < 0 ? -min : max));
  if (scale === 'ratio') return Math.log(v / min) / Math.log(max / min);
  const fraction = (v - min) / (max - min);
  return scale === 'time' ? Math.sqrt(fraction) : fraction;
}

export function positionValue(position: number, min: number, max: number, scale: ControlScale = 'linear') {
  const t = limit(position, 0, 1);
  if (t === 0 || max <= min) return min;
  if (t === 1) return max;
  if (scale === 'bipolar') return (2 * t - 1) * (t < 0.5 ? -min : max);
  if (scale === 'ratio') return min * (max / min) ** t;
  return min + (max - min) * (scale === 'time' ? t * t : t);
}

export function dragPosition(position: number, deltaY: number, fine: boolean) {
  return limit(position - deltaY / (fine ? 1800 : 180), 0, 1);
}

export function dialArc(position: number, centered: boolean) {
  const start = centered ? 0 : -135;
  const angle = 270 * limit(position, 0, 1) - 135;
  return { start, angle, sweep: angle - start };
}
