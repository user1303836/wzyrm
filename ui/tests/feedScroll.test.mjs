import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createFeedScroll, drawerCursors, feedEdges, mergeHistory, nearBottom, restoreAnchor, visibleAnchor } from '../src/lib/feedScroll.ts';

class Viewport extends EventTarget {
  scrollHeight = 1000;
  clientHeight = 400;
  style = { overflowAnchor: '' };
  #top = 0;
  get scrollTop() { return this.#top; }
  set scrollTop(top) { this.#top = Math.max(0, Math.min(top, this.scrollHeight - this.clientHeight)); }
  scroll(top) {
    this.scrollTop = top;
    this.dispatchEvent(new Event('scroll'));
  }
}

class Observer {
  observed = new Set();
  constructor(resize) { this.resize = resize; Observer.latest = this; }
  observe(el) { this.observed.add(el); }
  disconnect() { this.observed.clear(); }
  notify(el) { if (this.observed.has(el)) this.resize(); }
}
globalThis.ResizeObserver = Observer;
globalThis.CSS = { escape: id => id };

test('the bottom threshold tolerates fractional pixels, short feeds and overscroll', () => {
  const near = scrollTop => nearBottom({ scrollHeight: 1000, clientHeight: 400, scrollTop });
  assert.equal(near(575.5), false);
  assert.equal(near(576), true);
  assert.equal(near(599.5), true);
  assert.equal(near(620), true);
  assert.equal(nearBottom(new Viewport()), false);
  assert.equal(nearBottom({ scrollHeight: 100, clientHeight: 400, scrollTop: 0 }), true);
});

test('delayed scroll events from pinning do not cancel a later resize', () => {
  const scroll = createFeedScroll(), viewport = new Viewport(), content = {};
  const detach = scroll.attach(viewport, content);
  assert.equal(viewport.scrollTop, 600);
  assert.equal(viewport.style.overflowAnchor, 'none');
  viewport.scrollHeight += 250;
  viewport.dispatchEvent(new Event('scroll'));
  Observer.latest.notify(content);
  assert.equal(viewport.scrollTop, 850);
  viewport.clientHeight -= 100;
  Observer.latest.notify(viewport);
  assert.equal(viewport.scrollTop, 950);
  detach();
  assert.equal(viewport.style.overflowAnchor, '');
  viewport.scroll(100);
  viewport.scroll(950);
  assert.equal(Observer.latest.observed.size, 0);
});

test('reading history releases the bottom until scrolling back or sending', () => {
  const scroll = createFeedScroll(), viewport = new Viewport(), content = {};
  const detach = scroll.attach(viewport, content);
  viewport.scroll(320);
  assert.equal(Observer.latest.observed.size, 0);
  assert.equal(viewport.style.overflowAnchor, '');
  viewport.scrollHeight += 100;
  Observer.latest.notify(content);
  assert.equal(viewport.scrollTop, 320);
  viewport.scroll(690);
  viewport.scrollHeight += 100;
  Observer.latest.notify(content);
  assert.equal(viewport.scrollTop, 800);
  viewport.scroll(200);
  scroll.pin();
  assert.equal(viewport.scrollTop, 800);
  detach();
});

test('a centered jump survives growth and yields to manual scrolling', () => {
  const scroll = createFeedScroll(), viewport = new Viewport(), content = {};
  const detach = scroll.attach(viewport, content);
  let position = 300;
  scroll.center({ isConnected: true, scrollIntoView(options) {
    assert.equal(options.block, 'center');
    viewport.scrollTop = position;
  } });
  assert.equal(viewport.scrollTop, 300);
  position += 80;
  Observer.latest.notify(content);
  assert.equal(viewport.scrollTop, 380);
  position -= 60;
  scroll.realign();
  assert.equal(viewport.scrollTop, 320);
  viewport.scroll(200);
  scroll.realign();
  Observer.latest.notify(content);
  assert.equal(viewport.scrollTop, 200);
  detach();
});

test('a jump waits for the target when a live post renders before the page', () => {
  const scroll = createFeedScroll('marker'), viewport = new Viewport();
  let target = null;
  const content = { querySelector: selector => selector === '[data-item-id="marker"]' ? target : null };
  const detach = scroll.attach(viewport, content);
  assert.equal(viewport.scrollTop, 0);
  target = { isConnected: true, scrollIntoView: () => viewport.scrollTop = 230 };
  Observer.latest.notify(content);
  assert.equal(viewport.scrollTop, 230);
  detach();
});

test('restoring a collection position takes precedence once, including at zero', () => {
  const scroll = createFeedScroll(), viewport = new Viewport(), content = {};
  for (const top of [0, 210, 590]) {
    scroll.save(top);
    const detach = scroll.attach(viewport, content);
    viewport.dispatchEvent(new Event('scroll'));
    Observer.latest.notify(content);
    assert.equal(viewport.scrollTop, top);
    detach();
  }
  scroll.attach(viewport);
  assert.equal(viewport.scrollTop, 0);
  scroll.save(230);
  scroll.attach(viewport);
  assert.equal(viewport.scrollTop, 230);
  const detach = scroll.attach(viewport, content);
  assert.equal(viewport.scrollTop, 600);
  detach();
});

test('following resumes after a collection only if the saved bottom has not moved', () => {
  const scroll = createFeedScroll(), viewport = new Viewport(), content = {};
  let detach = scroll.attach(viewport, content);
  scroll.save(viewport.scrollTop);
  detach();
  detach = scroll.attach(viewport, content);
  viewport.scrollHeight += 100;
  Observer.latest.notify(content);
  assert.equal(viewport.scrollTop, 700);
  scroll.save(viewport.scrollTop);
  detach();
  viewport.scrollHeight += 100;
  detach = scroll.attach(viewport, content);
  Observer.latest.notify(content);
  assert.equal(viewport.scrollTop, 700);
  detach();
});

test('history uses opposite scroll edges for a chronological stream and a newest-first grid', () => {
  const el = new Viewport();
  assert.deepEqual(feedEdges(el, false), { older: true, newer: false, away: true });
  assert.deepEqual(feedEdges(el, true), { older: false, newer: true, away: false });
  el.scroll(600);
  assert.deepEqual(feedEdges(el, false), { older: false, newer: true, away: false });
  assert.deepEqual(feedEdges(el, true), { older: true, newer: false, away: true });
});

test('prepending grouped posts retains the reader even when the first timestamp disappears', () => {
  const el = new Viewport();
  el.scroll(70);
  el.getBoundingClientRect = () => ({ top: 60 });
  let added = 0;
  const rows = ['a', 'b'].map((itemId, index) => ({
    dataset: { itemId },
    getBoundingClientRect() {
      const top = 60 + added - el.scrollTop + (index ? (added ? 62 : 90) : 0);
      return { top, bottom: top + 90, height: 90 };
    }
  }));
  el.querySelectorAll = () => rows;
  el.querySelector = selector => rows.find(row => selector.includes(`"${row.dataset.itemId}"`));
  const anchor = visibleAnchor(el);
  assert.deepEqual(anchor, { id: 'b', offset: 20 });
  added = 400;
  assert.equal(restoreAnchor(el, anchor), true);
  assert.equal(el.scrollTop, 442);
  assert.deepEqual(visibleAnchor(el), anchor);
  assert.equal(restoreAnchor(el, { id: 'missing', offset: 0 }), false);
});

test('pages merge in newest-first order and retain live edits across both cursor boundaries', () => {
  const live = { id: 'b', body: 'edited' };
  const older = mergeHistory([live], [{ id: 'b' }, { id: 'a' }], 'older');
  assert.deepEqual(mergeHistory(older, [{ id: 'c' }, { id: 'b' }], 'newer'), [{ id: 'c' }, live, { id: 'a' }]);
});

test('drawers page past 100 rows using server order and keep both sides of a reply jump', () => {
  const items = Array.from({ length: 100 }, (_, i) => ({ id: String(150 - i) }));
  const page = { items, has_older: true, has_newer: true };
  const both = drawerCursors(page, { around: '100' });
  assert.deepEqual(both, { before: '51', after: '150' });
  const earlier = drawerCursors({ items: [{ id: '50' }], has_older: false, has_newer: true }, { before: '51' }, both);
  assert.deepEqual(earlier, { before: undefined, after: '150' });
  const later = drawerCursors({ items: [{ id: '151' }], has_newer: false, has_older: true }, { after: '150' }, earlier);
  assert.deepEqual(later, { before: undefined, after: undefined });
  assert.equal(drawerCursors({ ...page, items: [{ id: 'A' }, { id: 'Z' }] }).before, 'Z');
  assert.equal(drawerCursors(page, { before: '51' }).before, undefined);
});
