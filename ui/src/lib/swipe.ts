import { appendVelocitySample, computeSwipeVelocity, findTouchById, type VelocitySample } from './lightboxSwipe.ts';

const slop = 12;

type Gesture = {
  accepts?: (dx: number) => boolean;
  move: (dx: number) => void;
  finish: (dx: number, velocity: number) => void;
};

export function swipeCommits(dx: number, velocity: number, threshold: number) {
  if (Math.abs(dx) < 26) return false;
  if (Math.abs(velocity) >= 0.5) return Math.sign(velocity) === Math.sign(dx);
  return Math.abs(dx) >= threshold;
}

function canScroll(target: Element, root: HTMLElement, dx: number) {
  for (let el: Element | null = target; el && el !== root; el = el.parentElement) {
    const limit = el.scrollWidth - el.clientWidth;
    if (limit <= 1 || !el.clientWidth) continue;
    const style = getComputedStyle(el);
    if (!['auto', 'scroll', 'overlay'].includes(style.overflowX)) continue;
    const left = el.scrollLeft + (style.direction === 'rtl' ? limit : 0);
    if (dx > 0 ? left > 1 : left < limit - 1) return true;
  }
  return false;
}

export function horizontalSwipe(root: HTMLElement, begin: (target: Element) => Gesture | undefined) {
  const controller = new AbortController();
  const capture = { capture: true, signal: controller.signal };
  let gesture: Gesture | undefined;
  let start: { x: number; y: number; id: number };
  let dragging = false;
  let samples: VelocitySample[] = [];

  function cancel() {
    if (dragging) gesture?.finish(0, 0);
    dragging = false;
    gesture = undefined;
    samples = [];
  }

  root.addEventListener('touchstart', event => {
    cancel();
    if (event.touches.length !== 1 || event.defaultPrevented || !(event.target instanceof Element) ||
        window.getSelection()?.isCollapsed === false || (window.visualViewport?.scale ?? 1) > 1.01) return;
    gesture = begin(event.target);
    if (!gesture) return;
    const point = event.touches[0];
    start = { x: point.clientX, y: point.clientY, id: point.identifier };
    samples = [{ x: start.x, time: event.timeStamp }];
  }, { ...capture, passive: true });

  root.addEventListener('touchmove', event => {
    if (!gesture) return;
    const point = findTouchById(event.touches, start.id);
    if (!event.cancelable || event.touches.length !== 1 || !point) return cancel();
    const dx = point.clientX - start.x;
    const dy = point.clientY - start.y;
    if (!dragging) {
      if (Math.max(Math.abs(dx), Math.abs(dy)) < slop) return;
      if (Math.abs(dy) >= Math.abs(dx) || gesture.accepts?.(dx) === false ||
          window.getSelection()?.isCollapsed === false || !(event.target instanceof Element) ||
          canScroll(event.target, root, dx)) return cancel();
      dragging = true;
    }
    event.preventDefault();
    appendVelocitySample(samples, point.clientX, event.timeStamp);
    gesture.move(dx);
  }, { ...capture, passive: false });

  root.addEventListener('touchend', event => {
    if (!gesture) return;
    const point = findTouchById(event.changedTouches, start.id);
    if (!point) {
      if (event.touches.length === 0) cancel();
      return;
    }
    if (!dragging || event.touches.length) return cancel();
    if (event.cancelable) event.preventDefault();
    const velocity = computeSwipeVelocity(samples, event.timeStamp);
    gesture.finish(point.clientX - start.x, velocity);
    gesture = undefined;
    dragging = false;
    samples = [];
  }, { ...capture, passive: false });

  root.addEventListener('touchcancel', cancel, capture);
  window.addEventListener('blur', cancel, capture);
  window.addEventListener('resize', cancel, capture);
  return () => { controller.abort(); cancel(); };
}

const overlays = 'dialog[open], [role="dialog"]:not([data-wzyrm-part="rail"]), [role="menu"], [role="listbox"]';
const handles = 'input, textarea, select, [contenteditable], [role="slider"], audio, video, canvas, [data-wzyrm-part="video-player"]';

function ownsTouch(target: Element, root: HTMLElement) {
  for (let el: Element | null = target; el && el !== root; el = el.parentElement) {
    if (getComputedStyle(el).touchAction === 'none') return true;
  }
  return false;
}

export function sidebarSwipe(open: boolean, change: (open: boolean) => void) {
  return (root: HTMLElement) => {
    return horizontalSwipe(root, target => {
      const rail = root.querySelector<HTMLElement>('[data-wzyrm-part="rail"]');
      const shade = root.querySelector<HTMLElement>('[data-sidebar-backdrop]');
      if (!rail || !shade) return;
      if (open ? !rail.contains(target) && target !== shade : !target.closest('main')) return;
      if (target.closest(handles) || document.querySelector(overlays)) return;
      const width = rail.offsetWidth;
      if (!width) return;
      return {
        accepts: dx => (open ? dx < 0 : dx > 0) && !ownsTouch(target, root) && !document.querySelector(overlays),
        move(dx) {
          const x = Math.max(-width, Math.min(0, dx - (open ? 0 : width)));
          rail.dataset.swiping = shade.dataset.swiping = '';
          rail.style.transform = `translate3d(${x}px, 0, 0)`;
          shade.style.opacity = String(1 + x / width);
        },
        finish(dx, velocity) {
          delete rail.dataset.swiping;
          delete shade.dataset.swiping;
          rail.style.removeProperty('transform');
          shade.style.removeProperty('opacity');
          if ((open ? dx < 0 : dx > 0) && swipeCommits(dx, velocity, width * 0.36)) change(!open);
        }
      };
    });
  };
}
