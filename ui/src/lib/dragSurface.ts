import { containsPoint, hitTarget, type Destination } from './dragTargets.ts';
import { edgeVelocity, scrollStep } from './dragScroll.ts';

type Target = {
  node: HTMLElement;
  rect: DOMRect;
  inRail: boolean;
  destination: Destination | { kind: 'category'; id: string };
};

function readTarget(node: HTMLElement): Target['destination'] | undefined {
  const { threadDropId, channelDropId, channelDropSlug, dropCategory, drawerParent, dropLabel } = node.dataset;
  if (dropCategory) return { kind: 'category', id: dropCategory };
  if (channelDropId) {
    const channelId = channelDropId;
    if (drawerParent) return { kind: 'drawer', channelId, parentId: drawerParent, threadId: node.dataset.drawerThread, label: 'this thread' };
    if (threadDropId) return { kind: 'thread', channelId, threadId: threadDropId, label: dropLabel || 'thread' };
    if (channelDropSlug) return { kind: 'channel', channelId, slug: channelDropSlug, label: dropLabel || '#' + channelDropSlug };
  }
  if (node.matches('[data-wzyrm-part="shelf"], [data-empty-shelf-drop]')) return { kind: 'shelf', label: 'Shelf' };
}

const selector = '[data-channel-drop-id], [data-drop-category], [data-wzyrm-part="shelf"], [data-empty-shelf-drop]';

// Read geometry on invalidation only. The input path never queries layout, even during a fast sweep.
export function trackDragSurface(
  hover: (target: Destination | undefined, node?: HTMLElement) => void,
  reveal: (id: string) => void
) {
  const rail = document.querySelector?.<HTMLElement>('[data-workspace-rail]');
  let bounds: DOMRect | undefined;
  let targets: Target[] = [];
  let current: Target | undefined;
  let x = -1, y = -1, measuredTop = 0, railScroll = 0;
  let dirty = true, frame = 0, last = 0, remainder = 0;
  let dwell: ReturnType<typeof setTimeout> | undefined;
  const events = new AbortController();
  const { signal } = events;

  function measure() {
    dirty = false;
    bounds = rail?.getBoundingClientRect();
    measuredTop = rail?.scrollTop ?? 0;
    railScroll = 0;
    targets = [];
    for (const node of document.querySelectorAll?.<HTMLElement>(selector) ?? []) {
      const destination = readTarget(node);
      if (!destination) continue;
      const rect = node.getBoundingClientRect();
      if (rect.width && rect.height) targets.push({ node, rect, destination, inRail: !!rail?.contains(node) });
    }
  }

  function pick() {
    const target = hitTarget(targets, bounds, x, y, railScroll);
    if (target === current) return;
    const previous = current;
    current = target;
    const dest = target?.destination;
    // A reused row may now represent a different thread with the same title.
    if (previous && previous.node === target?.node && JSON.stringify(previous.destination) === JSON.stringify(dest)) return;
    clearTimeout(dwell);
    if (dest?.kind === 'category') {
      dwell = setTimeout(() => { reveal(dest.id); invalidate(); }, 220);
      hover(undefined);
    } else hover(dest, target?.node);
  }

  function velocity() {
    return bounds && containsPoint(bounds, x, y) ? edgeVelocity(y, bounds.top, bounds.bottom, 760) : 0;
  }

  function schedule() {
    if (!frame && !signal.aborted && typeof requestAnimationFrame !== 'undefined') frame = requestAnimationFrame(tick);
  }

  function invalidate() {
    dirty = true;
    schedule();
  }

  function scrolled() {
    if (!rail || dirty) return;
    railScroll = rail.scrollTop - measuredTop;
    pick();
  }

  function tick(now: number) {
    frame = 0;
    if (dirty) {
      measure();
      pick();
    }
    const speed = velocity();
    if (rail && speed) {
      const delta = scrollStep(speed, now, last) + remainder;
      remainder = delta % 1;
      last = now;
      const step = Math.trunc(delta);
      const next = measuredTop + railScroll + step;
      if (step) {
        rail.scrollTop = next;
        scrolled();
      }
      if (measuredTop + railScroll === next) schedule();
      else last = 0;
    } else last = remainder = 0;
  }

  measure();
  const observer = typeof MutationObserver !== 'undefined' ? new MutationObserver(invalidate) : null;
  const attributes = { attributes: true, attributeFilter: ['data-channel-drop-id', 'data-channel-drop-slug',
    'data-thread-drop-id', 'data-drop-label', 'data-drop-category', 'data-drawer-parent', 'data-drawer-thread'] };
  if (rail) observer?.observe(rail, { ...attributes, childList: true, subtree: true });
  const sizes = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(invalidate) : null;
  if (rail) sizes?.observe(rail);
  for (const target of targets) {
    if (target.inRail) continue;
    sizes?.observe(target.node);
    observer?.observe(target.node, attributes);
  }
  rail?.addEventListener('scroll', scrolled, { signal });
  window.addEventListener('resize', invalidate, { signal });
  invalidate();

  return {
    move(clientX: number, clientY: number, final = false) {
      x = clientX;
      y = clientY;
      if (final) measure();
      pick();
      if (velocity()) schedule();
      else last = remainder = 0;
    },
    destroy() {
      events.abort();
      observer?.disconnect();
      sizes?.disconnect();
      if (frame) cancelAnimationFrame(frame);
      clearTimeout(dwell);
    }
  };
}
