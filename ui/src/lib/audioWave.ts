export function audioWave(samples: readonly number[] | undefined, box: DOMRectReadOnly | undefined, scale: number) {
  const cssWidth = box?.width ?? 0;
  const width = Math.max(1, Math.round(cssWidth * scale));
  const height = Math.max(1, Math.round((box?.height ?? 0) * scale));
  const gap = Math.round(2 * scale);
  const slots = Math.max(1, Math.floor((cssWidth + 2) / 3.5));
  // Below 1×, a rounded gap can leave less than one physical pixel per bar.
  const count = Math.min(samples?.length ?? 0, slots, Math.floor((width + gap) / (1 + gap)));
  const edge = (i: number) => Math.round(i * (width + gap) / count);
  const bars = Array.from({ length: count }, (_, i) => ({ peak: 0, left: edge(i), right: edge(i + 1) - gap }));
  samples?.forEach((value, i) => {
    const bar = bars[Math.floor(i * count / samples.length)];
    bar.peak = Math.max(bar.peak, value);
  });
  return { width, height, scale, bars };
}
