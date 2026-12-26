export const phoneLayout = '(width < 48rem), (pointer: coarse) and (width < 64rem) and (height < 32rem)';

export function fitViewport(node: HTMLElement) {
  const viewport = window.visualViewport;
  if (!viewport || !navigator.maxTouchPoints) return;
  // Some keyboards resize only the visual viewport. Preserve browser pinch zoom.
  const resize = () => {
    node.style.maxHeight = viewport.scale === 1 && viewport.height < window.innerHeight - 1
      ? `${viewport.height}px` : '';
  };
  resize();
  viewport.addEventListener('resize', resize);
  window.addEventListener('resize', resize);
  return {
    destroy() {
      viewport.removeEventListener('resize', resize);
      window.removeEventListener('resize', resize);
    }
  };
}

export function positionActionToast(node: HTMLElement, preferredBottom: number) {
  const frame = node.closest<HTMLElement>('.app-viewport')!;
  const viewport = window.visualViewport;
  function place() {
    // The fitted frame includes the safe area padding, even when only the visual viewport shrinks.
    const insets = getComputedStyle(frame);
    const origin = viewport?.scale === 1 ? viewport.offsetTop : 0;
    const top = origin + parseFloat(insets.paddingTop) + 8;
    const bottom = origin + frame.clientHeight - parseFloat(insets.paddingBottom);
    const toast = node.getBoundingClientRect();
    let y = Math.max(top, bottom - preferredBottom - toast.height);
    const bar = frame.querySelector('[data-wzyrm-part="selection-bar"]');
    const bounds = bar?.getBoundingClientRect();
    if (bounds && toast.left < bounds.right && y + toast.height > bounds.top && y < bounds.bottom) {
      const below = Math.min(bounds.bottom + 8, bottom - 10 - toast.height);
      const field = bar?.querySelector('input')?.getBoundingClientRect();
      if (below >= (field?.bottom ?? bounds.bottom)) y = below;
    }
    node.style.top = `${y}px`;
  }
  const observer = new ResizeObserver(place);
  observer.observe(frame);
  observer.observe(node);
  viewport?.addEventListener('scroll', place);
  place();
  return {
    update(bottom: number) {
      preferredBottom = bottom;
      place();
    },
    destroy() {
      observer.disconnect();
      viewport?.removeEventListener('scroll', place);
    }
  };
}
