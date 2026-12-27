import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  adjustFeedScroll, captureHistoryAnchors, createFeedScroll, drawerCursors, feedEdges, fetchAnchoredPage, historyCursor, historyPosition, mergeHistory,
  nearBottom, realignPinnedBottom, registerFeedWindow, restoreAnchor, setFeedScrollTop, visibleAnchor, visibleAnchorPair
} from '../src/lib/feedScroll.ts';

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

test('completing a page cannot repeatedly trigger the same edge until the reader leaves it', () => {
  for (const headAtTop of [true, false]) {
    const scroll = createFeedScroll(), el = new Viewport();
    el.scrollHeight = 4000;
    const top = headAtTop ? 'newer' : 'older';
    const bottom = headAtTop ? 'older' : 'newer';
    assert.ok(scroll.edges(el, headAtTop)[top]);
    assert.equal(scroll.edges(el, headAtTop, top)[top], false);
    el.scrollHeight += 100;
    assert.equal(scroll.edges(el, headAtTop)[top], false);
    el.scroll(3700);
    assert.ok(scroll.edges(el, headAtTop)[bottom]);
    assert.equal(scroll.edges(el, headAtTop, bottom)[bottom], false);
    el.scroll(0);
    assert.ok(scroll.edges(el, headAtTop)[top]);
  }
});

test('channel cursors exclude local drops and only search uses offsets', () => {
  const queued = { id: 'queued-local', _queued: true };
  const rows = [queued, { id: 'a' }, { id: 'z' }];
  assert.deepEqual(historyCursor(rows, 'older', false), { before: 'z' });
  assert.deepEqual(historyCursor(rows, 'newer', false), { after: 'a' });
  assert.deepEqual(historyCursor(rows, 'older', true), { offset: 2 });
  assert.equal(historyCursor([queued], 'older', false), undefined);
});

test('prepending grouped posts retains the reader even when the first timestamp disappears', () => {
  const el = new Viewport();
  el.scroll(70);
  el.getBoundingClientRect = () => ({ top: 60, bottom: 460 });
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
  assert.deepEqual(historyPosition(el, true).anchor, { id: 'a', offset: -70 });
  const anchor = visibleAnchor(el);
  assert.deepEqual(anchor, { id: 'b', offset: 20 });
  added = 400;
  assert.equal(restoreAnchor(el, anchor), true);
  assert.equal(el.scrollTop, 442);
  assert.deepEqual(visibleAnchor(el), anchor);
  assert.equal(restoreAnchor(el, { id: 'missing', offset: 0 }), false);
});

test('only the tall visible card anchors a virtual window with a distant retained row', () => {
  const el = new Viewport();
  el.scroll(100);
  el.getBoundingClientRect = () => ({ top: 60, bottom: 460 });
  let added = 0, synced;
  function row(itemId, y, height) {
    return { dataset: { itemId }, getBoundingClientRect() {
      const top = 60 + y + added - el.scrollTop;
      return { top, bottom: top + height, height };
    } };
  }
  const tall = row('tall', 20, 2700);
  el.querySelectorAll = () => [tall, row('retained', 24000, 100)];
  el.querySelector = () => tall;
  const position = historyPosition(el, true);
  assert.deepEqual(position.anchor, { id: 'tall', offset: -80 });
  el.scrollHeight += 20000;
  const unregister = registerFeedWindow(el, id => {
    assert.equal(id, 'tall');
    added = 18322;
    return () => { synced = el.scrollTop; };
  });
  position.restore();
  assert.equal(synced, 18422);
  assert.deepEqual(visibleAnchor(el), position.anchor);
  unregister();
});

test('a virtual gap or removed row falls back to the prepended height exactly once', () => {
  for (const missing of [true, false]) {
    const el = new Viewport();
    el.scroll(125);
    el.getBoundingClientRect = () => ({ top: 60, bottom: 460 });
    el.querySelectorAll = () => [{
      dataset: { itemId: 'old' },
      getBoundingClientRect: () => ({ top: missing ? 800 : 80, bottom: 900, height: missing ? 100 : 820 })
    }];
    el.querySelector = () => null;
    const position = historyPosition(el, true);
    assert.equal(position.anchor?.id, missing ? undefined : 'old');
    el.scrollHeight += 24000;
    el.scrollTop += 24000;
    position.restore();
    assert.equal(el.scrollTop, 24125);
    const append = historyPosition(el, false);
    el.scrollHeight += 20000;
    append.restore();
    assert.equal(el.scrollTop, 24125);
  }
});

test('pages merge in newest-first order and retain live edits across both cursor boundaries', () => {
  const live = { id: 'b', body: 'edited' };
  const older = mergeHistory([live], [{ id: 'b' }, { id: 'a' }, { id: 'a' }], 'older');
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

test('small upward scroll immediately releases bottom pin while bounce-back stays pinned', () => {
  const scroll = createFeedScroll(), viewport = new Viewport(), content = {};
  const detach = scroll.attach(viewport, content);
  assert.equal(scroll.reading, false);
  assert.equal(viewport.scrollTop, 600);
  // Rubber-band bounce-back within 2px of bottom stays pinned.
  viewport.scroll(599);
  assert.equal(scroll.reading, false);
  // Intentional small upward scroll (12px) releases bottom immediately so resizes do not snap back.
  viewport.scroll(588);
  assert.equal(scroll.reading, true);
  viewport.scrollHeight += 300;
  Observer.latest.notify(content);
  assert.equal(viewport.scrollTop, 588);
  // Even if ResizeObserver fires after an upward scrollTop move BEFORE the async scroll event,
  // align() must release bottom rather than yanking the reader back down.
  scroll.pin();
  assert.equal(scroll.reading, false);
  assert.equal(viewport.scrollTop, 900);
  viewport.scrollTop = 200; // no scroll event dispatched yet
  viewport.scrollHeight -= 10;
  Observer.latest.notify(content);
  assert.equal(scroll.reading, true);
  assert.equal(viewport.scrollTop, 200);
  detach();
});

test('adjustFeedScroll and setFeedScrollTop sync lastTop and never re-pin bottom on compensation writes', () => {
  const scroll = createFeedScroll(), viewport = new Viewport(), content = {};
  const detach = scroll.attach(viewport, content);
  viewport.scroll(560);
  assert.equal(scroll.reading, true);
  // Positive compensation write near the bottom must not look like a user scrolling down to re-pin.
  viewport.scrollHeight += 20;
  adjustFeedScroll(viewport, 20);
  viewport.dispatchEvent(new Event('scroll'));
  assert.equal(scroll.reading, true);
  assert.equal(viewport.scrollTop, 580);
  // Explicit setFeedScrollTop also suppresses synthetic scroll events.
  setFeedScrollTop(viewport, 590);
  viewport.dispatchEvent(new Event('scroll'));
  assert.equal(scroll.reading, true);
  assert.equal(viewport.scrollTop, 590);
  // realignPinnedBottom snaps only when pinned to bottom, never while reading or centered.
  viewport.scrollHeight += 200;
  realignPinnedBottom(viewport);
  assert.equal(viewport.scrollTop, 590);
  scroll.pin();
  assert.equal(viewport.scrollTop, 820);
  viewport.scrollHeight += 150;
  realignPinnedBottom(viewport);
  assert.equal(viewport.scrollTop, 970);
  detach();
});

test('captureHistoryAnchors anchors non-bottom Stream reads even on <=100 non-virtualized posts and yields primary + fallback', () => {
  const el = new Viewport();
  el.scrollHeight = 4000;
  el.clientHeight = 400;
  el.getBoundingClientRect = () => ({ top: 0, bottom: 400 });
  const rows = [
    { dataset: { itemId: 'post-39' }, getBoundingClientRect: () => ({ top: -12, bottom: 38, height: 50 }) },
    { dataset: { itemId: 'post-40' }, getBoundingClientRect: () => ({ top: 38, bottom: 88, height: 50 }) },
    { dataset: { itemId: 'post-41' }, getBoundingClientRect: () => ({ top: 88, bottom: 138, height: 50 }) }
  ];
  el.querySelectorAll = () => rows;

  // At the live bottom of a 100-item stream, no anchor is captured so return tracks latest.
  el.scroll(3600);
  assert.deepEqual(captureHistoryAnchors(el, {
    viewMode: 'stream', headAtTop: false, hasNewer: false, awayFromLatest: false, itemCount: 100
  }), {});

  // Scrolled up even modestly (50px > 24px nearBottom, < 96px awayFromLatest) on a 100-item non-virtualized stream.
  el.scroll(3550);
  const pair = captureHistoryAnchors(el, {
    viewMode: 'stream', headAtTop: false, hasNewer: false, awayFromLatest: false, itemCount: 100
  });
  // First rendered row is clipped, so visibleAnchorPair skips it for primary and takes post-40 + post-41.
  assert.deepEqual(pair, {
    anchor: { id: 'post-40', offset: 38 },
    anchorFallback: { id: 'post-41', offset: 88 }
  });

  // When a non-first row is partially visible, it is kept as primary with the next row as fallback.
  const fullList = [
    { dataset: { itemId: 'post-1' }, getBoundingClientRect: () => ({ top: -1200, bottom: -1150, height: 50 }) },
    ...rows
  ];
  el.querySelectorAll = () => fullList;
  el.scroll(1273);
  assert.deepEqual(visibleAnchorPair(el), {
    anchor: { id: 'post-39', offset: -12 },
    anchorFallback: { id: 'post-40', offset: 38 }
  });
  assert.deepEqual(captureHistoryAnchors(el, {
    viewMode: 'stream', headAtTop: false, hasNewer: false, awayFromLatest: true, itemCount: 100
  }), {
    anchor: { id: 'post-39', offset: -12 },
    anchorFallback: { id: 'post-40', offset: 38 }
  });

  // Short non-scrollable feed stays unanchored at bottom.
  const short = new Viewport();
  short.scrollHeight = 300;
  short.clientHeight = 400;
  short.getBoundingClientRect = () => ({ top: 0, bottom: 400 });
  short.querySelectorAll = () => fullList;
  assert.deepEqual(captureHistoryAnchors(short, {
    viewMode: 'stream', headAtTop: false, hasNewer: false, awayFromLatest: false, itemCount: 5
  }), {});

  // Reading an older window (hasNewer=true) always captures an anchor even at the bottom of that page.
  el.scroll(3600);
  assert.deepEqual(captureHistoryAnchors(el, {
    viewMode: 'stream', headAtTop: false, hasNewer: true, awayFromLatest: false, itemCount: 100
  }), {
    anchor: { id: 'post-39', offset: -12 },
    anchorFallback: { id: 'post-40', offset: 38 }
  });
});

test('fetchAnchoredPage falls back to secondary anchor and then latest page on 404, while propagating other errors', async () => {
  const a = { id: 'post-39', offset: -12 };
  const b = { id: 'post-40', offset: 38 };
  const is404 = err => err?.status === 404;

  // Primary succeeds.
  const calls1 = [];
  const res1 = await fetchAnchoredPage(async id => { calls1.push(id); return { ok: id }; }, [a, b], is404);
  assert.deepEqual(calls1, ['post-39']);
  assert.deepEqual(res1, { page: { ok: 'post-39' }, anchor: a });

  // Primary deleted (404) -> fallback succeeds.
  const calls2 = [];
  const res2 = await fetchAnchoredPage(async id => {
    calls2.push(id);
    if (id === 'post-39') throw Object.assign(new Error('gone'), { status: 404 });
    return { ok: id };
  }, [a, a, b], is404);
  assert.deepEqual(calls2, ['post-39', 'post-40']);
  assert.deepEqual(res2, { page: { ok: 'post-40' }, anchor: b });

  // Both deleted (404) -> graceful fallback to latest page with no anchor.
  const calls3 = [];
  const res3 = await fetchAnchoredPage(async id => {
    calls3.push(id);
    if (id) throw Object.assign(new Error('gone'), { status: 404 });
    return { ok: 'latest' };
  }, [a, b], is404);
  assert.deepEqual(calls3, ['post-39', 'post-40', undefined]);
  assert.deepEqual(res3, { page: { ok: 'latest' } });

  // Non-404 errors (e.g. 503) propagate immediately without masking failures.
  await assert.rejects(
    fetchAnchoredPage(async () => { throw Object.assign(new Error('down'), { status: 503 }); }, [a, b], is404),
    /down/
  );
});
