export const phoneLayout = '(width < 48rem), (pointer: coarse) and (width < 64rem) and (height < 32rem)';

export function visualViewportBounds(node: HTMLElement) {
  const frame = node.closest<HTMLElement>('.app-viewport');
  const viewport = window.visualViewport;
  const insets = frame ? getComputedStyle(frame) : null;
  const padTop = insets ? parseFloat(insets.paddingTop) || 0 : 0;
  const padBottom = insets ? parseFloat(insets.paddingBottom) || 0 : 0;
  const unzoomed = Boolean(viewport && viewport.scale === 1);
  const originTop = unzoomed ? viewport!.offsetTop : 0;
  const viewportHeight = unzoomed ? viewport!.height : window.innerHeight;
  const frameHeight = frame ? Math.min(frame.clientHeight || viewportHeight, viewportHeight) : viewportHeight;
  const top = originTop + padTop;
  const bottom = originTop + frameHeight - padBottom;
  return { top, bottom, height: Math.max(0, bottom - top), viewportHeight };
}

export function composerHeights(input: {
  available: number;
  viewportHeight: number;
  outerChrome: number;
  stagedHeight: number;
  hasStaged: boolean;
}): { compact: boolean; stagedMax: number | null; textareaMax: number } {
  const compact = input.viewportHeight < 420;
  const minRow = 52;
  const rowPad = 14;
  const desiredTextarea = Math.min(176, Math.max(32, Math.floor(input.viewportHeight * 0.3)));
  const faceBudget = Math.max(minRow, Math.floor(input.available - input.outerChrome));
  if (input.hasStaged && input.stagedHeight > 0) {
    const preferredRow = Math.max(minRow, Math.min(desiredTextarea + rowPad, Math.floor(faceBudget * 0.45)));
    const stagedAllowance = Math.max(0, Math.min(faceBudget - preferredRow, faceBudget - minRow));
    const stagedMax = input.stagedHeight > stagedAllowance ? stagedAllowance : null;
    const actualStaged = stagedMax !== null ? Math.min(input.stagedHeight, stagedMax) : input.stagedHeight;
    const rowSpace = Math.max(minRow, faceBudget - actualStaged);
    const textareaMax = Math.max(32, Math.min(desiredTextarea, rowSpace - rowPad));
    return { compact, stagedMax, textareaMax };
  }
  const textareaMax = Math.max(32, Math.min(desiredTextarea, Math.max(minRow, faceBudget) - rowPad));
  return { compact, stagedMax: null, textareaMax };
}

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
  window.addEventListener('orientationchange', resize);
  return {
    destroy() {
      viewport.removeEventListener('resize', resize);
      window.removeEventListener('resize', resize);
      window.removeEventListener('orientationchange', resize);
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
