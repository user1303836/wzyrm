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
