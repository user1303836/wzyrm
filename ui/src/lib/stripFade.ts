const strips = new WeakMap<HTMLElement, ReturnType<typeof observeStrip>>();

function observeStrip(strip: HTMLElement) {
  let count = 0;
  const clipped = new Set<HTMLElement>();

  function refresh() {
    if (!clipped.size) return;
    const bounds = strip.getBoundingClientRect();
    const rtl = getComputedStyle(strip).direction === 'rtl';
    const scale = bounds.width / strip.offsetWidth || 1;
    const end = strip.scrollWidth - strip.clientWidth;
    const x = rtl ? end + strip.scrollLeft : strip.scrollLeft;
    const cuts = Array.from(clipped, image => {
      const rect = image.getBoundingClientRect();
      const left = (bounds.left - rect.left) / scale;
      const right = (rect.right - bounds.right) / scale;
      return { image, left, right };
    });
    for (const { image, left, right } of cuts) {
      if (left > 0 && x >= 1) image.dataset.clipped = 'left';
      else if (right > 0 && end - x >= 1) image.dataset.clipped = 'right';
      else {
        delete image.dataset.clipped;
        continue;
      }
      image.style.setProperty('--strip-cut', Math.max(left, right) + 'px');
    }
  }

  // Only the partially visible bitmaps need a measurement while scrolling.
  const visibility = new IntersectionObserver((entries) => {
    for (const entry of entries) {
      const image = entry.target as HTMLElement;
      if (entry.isIntersecting && entry.intersectionRatio < 1) clipped.add(image);
      else {
        clipped.delete(image);
        delete image.dataset.clipped;
      }
    }
    refresh();
  }, { root: strip, threshold: [0, 1] });
  const resize = new ResizeObserver(refresh);
  resize.observe(strip);
  strip.addEventListener('scroll', refresh, { passive: true });
  return (image: HTMLImageElement) => {
    count++;
    visibility.observe(image);
    return {
      destroy() {
        visibility.unobserve(image);
        clipped.delete(image);
        if (--count) return;
        visibility.disconnect();
        resize.disconnect();
        strip.removeEventListener('scroll', refresh);
        strips.delete(strip);
      }
    };
  };
}

export function stripFade(image: HTMLImageElement) {
  const strip = image.closest<HTMLElement>(
    '.filmstrip, [data-wzyrm-part="shelf"] .track, [data-wzyrm-part="quick-find"] .strip, [data-staged-strip]'
  );
  if (!strip) return;
  const observe = strips.get(strip) ?? observeStrip(strip);
  strips.set(strip, observe);
  return observe(image);
}
