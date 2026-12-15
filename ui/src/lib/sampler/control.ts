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
