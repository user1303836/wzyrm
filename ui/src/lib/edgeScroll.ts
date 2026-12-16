// Pixels per second, independent of both display refresh and dragover frequency.
export function edgeVelocity(point: number, start: number, end: number, zone = 56) {
  const depth = Math.min(zone, (end - start) / 2);
  if (depth <= 0 || point < start || point > end) return 0;
  if (point < start + depth) return -840 * (1 - (point - start) / depth);
  if (point > end - depth) return 840 * (1 - (end - point) / depth);
  return 0;
}

const scope = '[data-wzyrm-part="feed"], [data-wzyrm-part="rail"], .workspace-drawer, [data-wzyrm-part="around-time"], [data-wzyrm-part="quick-find"]';

export function installEdgeScroll() {
  let viewport: HTMLElement | undefined;
  let frame = 0;
  let velocity = 0;
  let previous = 0;
  let remainder = 0;
  let pointer: number | undefined;

  function stop() {
    cancelAnimationFrame(frame);
    frame = remainder = 0;
    viewport = undefined;
  }

  function step(now: number) {
    if (!viewport?.isConnected) return stop();
    const top = viewport.scrollTop;
    // The first frame timestamp can predate dragover within the same refresh.
    const delta = velocity * Math.max(0, Math.min(40, now - previous)) / 1000 + remainder;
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
        velocity = edgeVelocity(y, top, bottom);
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
    if (e.dataTransfer?.types.some(type => type === 'Files' || type.startsWith('application/x-wzyrm-'))) {
      move(e.target, e.clientY);
    } else stop();
  }, options);
  window.addEventListener('dragleave', e => {
    if (!(e.relatedTarget instanceof Node && viewport?.contains(e.relatedTarget))) stop();
  }, options);
  window.addEventListener('pointerdown', e => {
    end();
    if (e.button === 0 && e.target instanceof Element && e.target.closest('[data-move-item-grip], [data-wzyrm-part="shelf"] .tile')) {
      pointer = e.pointerId;
    }
  }, options);
  window.addEventListener('pointermove', e => {
    if (pointer !== e.pointerId) return;
    if (!e.buttons) end();
    else move(document.elementFromPoint(e.clientX, e.clientY), e.clientY);
  }, options);
  window.addEventListener('pointerout', e => {
    if (pointer === e.pointerId && !e.relatedTarget) stop();
  }, options);
  function end() {
    pointer = undefined;
    stop();
  }
  for (const event of ['drop', 'dragend', 'pointerup', 'pointercancel', 'blur', 'pagehide']) {
    window.addEventListener(event, end, options);
  }
  window.addEventListener('keydown', e => { if (e.key === 'Escape') end(); }, options);
  return () => { controller.abort(); end(); };
}
