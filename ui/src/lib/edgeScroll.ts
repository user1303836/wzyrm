// Keep the center of a fully visible 26 px thread row outside the scroll zone.
export const railEdgeZone = 12;

// Pixels per second, independent of both display refresh and dragover frequency.
export function edgeVelocity(point: number, start: number, end: number, zone = 56, speed = 840) {
  const depth = Math.min(zone, (end - start) / 2);
  if (depth <= 0 || point < start || point > end) return 0;
  if (point < start + depth) return -speed * (1 - (point - start) / depth);
  if (point > end - depth) return speed * (1 - (end - point) / depth);
  return 0;
}

// A captured marquee continues at full speed outside the viewport.
export function marqueeVelocity(y: number, top: number, bottom: number) {
  return edgeVelocity(Math.min(bottom, Math.max(top, y)), top, bottom, Math.min(56, (bottom - top) / 3), 1200);
}

export function scrollStep(velocity: number, now: number, previous: number) {
  return velocity * (previous ? Math.min(40, Math.max(0, now - previous)) : 1000 / 60) / 1000;
}

const scope = '[data-wzyrm-part="feed"], [data-wzyrm-part="rail"], .workspace-drawer, [data-wzyrm-part="around-time"], [data-wzyrm-part="quick-find"]';

export function installEdgeScroll(workspaceActive: () => boolean) {
  let viewport: HTMLElement | undefined;
  let frame = 0;
  let velocity = 0;
  let previous = 0;
  let remainder = 0;

  function stop() {
    cancelAnimationFrame(frame);
    frame = remainder = 0;
    viewport = undefined;
  }

  function step(now: number) {
    if (!viewport?.isConnected) return stop();
    const top = viewport.scrollTop;
    // The first frame timestamp can predate dragover within the same refresh.
    const delta = scrollStep(velocity, now, previous) + remainder;
    previous = now;
    viewport.scrollTop += Math.trunc(delta);
    remainder = delta - Math.trunc(delta);
    if (Math.abs(delta) >= 1 && top === viewport.scrollTop) return stop();
    frame = requestAnimationFrame(step);
  }

  function move(target: EventTarget | null, y: number) {
    if (!(target instanceof Element)) return stop();
    const root = target.closest(scope);
    if (!root) return stop();
    for (let node: Element | null = target; node; node = node.parentElement) {
      if (node instanceof HTMLElement && node.scrollHeight > node.clientHeight &&
          /auto|scroll/.test(getComputedStyle(node).overflowY)) {
        const { top, bottom } = node.getBoundingClientRect();
        velocity = edgeVelocity(y, top, bottom, node.hasAttribute('data-workspace-rail') ? railEdgeZone : undefined);
        if (!velocity) return stop();
        if (node !== viewport) {
          stop();
          viewport = node;
          previous = performance.now();
          frame = requestAnimationFrame(step);
        }
        return;
      }
      if (node === root) break;
    }
    stop();
  }

  const controller = new AbortController();
  const options = { capture: true, signal: controller.signal };
  window.addEventListener('dragover', e => {
    if (workspaceActive()) return stop();
    if (e.dataTransfer?.types.some(type => type === 'Files' || type.startsWith('application/x-wzyrm-'))) {
      move(e.target, e.clientY);
    } else stop();
  }, options);
  window.addEventListener('dragleave', e => {
    if (!(e.relatedTarget instanceof Node && viewport?.contains(e.relatedTarget))) stop();
  }, options);
  for (const event of ['drop', 'dragend', 'pointerdown', 'pointerup', 'pointercancel', 'blur', 'pagehide']) {
    window.addEventListener(event, stop, options);
  }
  window.addEventListener('keydown', e => { if (e.key === 'Escape') stop(); }, options);
  return () => { controller.abort(); stop(); };
}
