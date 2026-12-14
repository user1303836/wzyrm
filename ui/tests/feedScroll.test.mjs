import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createFeedScroll, nearBottom } from '../src/lib/feedScroll.ts';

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
