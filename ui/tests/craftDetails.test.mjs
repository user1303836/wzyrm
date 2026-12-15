import assert from 'node:assert/strict';
import { test } from 'node:test';
import { resolveAction } from '../src/lib/contextMenu.ts';
import { copyFeedbackPosition } from '../src/lib/copyFeedback.ts';
import { createDrafts } from '../src/lib/drafts.ts';
import { advanceDragPreview } from '../src/lib/dragPreview.ts';
import { filenameSuffix } from '../src/lib/filename.ts';
import { edgeVelocity } from '../src/lib/edgeScroll.ts';
import { captureFeedAnchor, restoreFeedAnchor } from '../src/lib/feedScroll.ts';
import { gridNeighbor } from '../src/lib/focus.ts';
import { dismissLayer } from '../src/lib/layerStack.ts';
import { loadLocalCache, saveLocalCache } from '../src/lib/localCache.ts';
import { readingLimit, readingPosition, saveReadingPosition } from '../src/lib/readingPosition.ts';

function storage(t) {
  const values = new Map();
  const old = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: key => values.get(key) ?? null,
      setItem: (key, value) => values.set(key, value),
      removeItem: key => values.delete(key)
    }
  });
  t.after(() => {
    if (old) Object.defineProperty(globalThis, 'localStorage', old);
    else delete globalThis.localStorage;
  });
  return values;
}

test('Escape consumes one layer before teardown, including when focus moves to a parent', () => {
  const log = [];
  const key = (props = {}) => ({
    key: 'Escape', ...props,
    preventDefault() { this.defaultPrevented = true; },
    stopImmediatePropagation() { log.push('stop'); }
  });
  const event = key();
  const drawer = () => log.push('drawer');
  const menu = () => {
    log.push('menu');
    assert.equal(dismissLayer(event, [drawer]), false);
  };
  assert.equal(dismissLayer(event, [null, false, menu, drawer]), true);
  assert.deepEqual(log, ['stop', 'menu']);
  assert.equal(dismissLayer(key({ repeat: true }), [drawer]), true);
  assert.equal(dismissLayer(key({ isComposing: true }), [drawer]), false);
  assert.equal(dismissLayer(key({ key: 'Enter' }), [drawer]), false);
  assert.equal(dismissLayer(key(), []), false);
  assert.equal(dismissLayer(key(), [drawer]), true);
  assert.deepEqual(log, ['stop', 'menu', 'stop', 'stop', 'drawer']);
});

test('reading progress is per library, touched on read, and yields to explicit jumps', t => {
  const values = storage(t);
  for (let i = 0; i < readingLimit; i++) saveReadingPosition('a', String(i), i + 0.5);
  saveReadingPosition('b', '0', 740);
  assert.equal(readingPosition('a', '0'), 0.5);
  saveReadingPosition('a', 'new', 300);
  assert.equal(readingPosition('a', '1'), 0);
  assert.equal(readingPosition('a', '0', { quote: { quote: 'a passage' } }), 0);
  assert.equal(readingPosition('a', '0', { highlightQuery: { source: 'article' } }), 0);
  assert.equal(readingPosition('a', '0'), 0.5);
  saveReadingPosition('a', '0', 0);
  assert.equal(readingPosition('a', '0'), 0);
  assert.equal(readingPosition('b', '0'), 740);
  for (const key of values.keys()) values.set(key, 'malformed');
  assert.equal(readingPosition('b', '0'), 0);
});

function snapshot() {
  return {
    categories: [{ id: 'personal', name: 'Personal' }],
    channels: [{ id: 'c', name: 'Studio', slug: 'studio', default_view: 'stream' }],
    tags: [{ id: 't', name: 'print' }],
    savedViews: [{ id: 'v', name: 'References', query: 'type:image' }],
    channelId: 'c',
    items: Array.from({ length: 50 }, (_, i) => ({
      id: String(i), seq: 50 - i, channel_id: 'c', body: 'Draft ' + i, created_at: '2026-05-07',
      attachments: [{ id: 'a', filename: 'print.png', kind: 'image', mime_type: 'image/png',
        content_url: '/file', waveform: [1], extracted_text: 'OCR' }],
      links: [{ id: 'l', domain: 'sample.test', url: 'https://sample.test', article_text: 'long article' }]
    }))
  };
}

test('warm snapshots isolate hubs and libraries, keep the latest 40, and skip queued or unrelated rows', t => {
  const values = storage(t);
  const data = snapshot();
  data.items[0]._queued = true;
  data.items[1].channel_id = 'other';
  saveLocalCache('https://a/', 'lib', data);
  assert.equal(loadLocalCache('https://b', 'lib'), null);
  assert.equal(loadLocalCache('https://a', 'other'), null);
  assert.equal(loadLocalCache('https://a', null), null);
  const cache = loadLocalCache('https://a', 'lib');
  assert.equal(cache.channelId, 'c');
  for (const field of ['categories', 'channels', 'tags', 'savedViews']) assert.deepEqual(cache[field], data[field]);
  assert.equal(cache.items.length, 40);
  assert.equal(cache.items[0].id, '2');
  assert.equal(cache.items.at(-1).id, '41');
  assert.doesNotMatch([...values.values()][0], /waveform|extracted_text|article_text/);
  assert.ok(data.items[2].links[0].article_text);
});

test('invalid, mismatched, oversized and inaccessible startup storage fail closed', t => {
  const values = storage(t);
  const data = snapshot();
  data.items[0].body = 'x'.repeat(300_000);
  saveLocalCache('hub', 'lib', data);
  const [[key, raw]] = values;
  assert.ok(raw.length < 256 * 1024);
  assert.equal(loadLocalCache('hub', 'lib').items[0].id, '1');
  for (const corrupt of [
    'broken', 'null', '{}', 'x'.repeat(300_000),
    JSON.stringify({ ...data, scope: 'foreign' }),
    JSON.stringify({ ...JSON.parse(raw), items: [null] }),
    raw.replace('"default_view":"stream"', '"default_view":"unknown"'),
    raw.replace('"kind":"image"', '"kind":"image","tags":[null]'),
    raw.replace('"2026-05-07"', '"invalid"'),
    JSON.stringify({ ...JSON.parse(raw), tags: { bad: true } }),
    JSON.stringify({ ...JSON.parse(raw), channels: [] })
  ]) {
    values.set(key, corrupt);
    assert.equal(loadLocalCache('hub', 'lib'), null);
    assert.equal(values.size, 0);
  }
  localStorage.setItem = localStorage.getItem = () => { throw Error('storage unavailable'); };
  saveLocalCache('hub', 'lib', data);
  assert.equal(loadLocalCache('hub', 'lib'), null);
});

test('drag velocity scales with distance into each 56px edge, including short panes', () => {
  assert.equal(edgeVelocity(10, 10, 310), -840);
  assert.equal(edgeVelocity(38, 10, 310), -420);
  assert.equal(edgeVelocity(66, 10, 310), 0);
  assert.equal(edgeVelocity(254, 10, 310), 0);
  assert.equal(edgeVelocity(282, 10, 310), 420);
  assert.equal(edgeVelocity(310, 10, 310), 840);
  assert.equal(edgeVelocity(311, 10, 310), 0);
  assert.equal(edgeVelocity(20, 0, 40), 0);
  assert.equal(edgeVelocity(10, 0, 40), -420);
  assert.equal(edgeVelocity(0, 0, 0), 0);
});

test('copy feedback stays near the click and inside the viewport', () => {
  assert.deepEqual(copyFeedbackPosition({ x: 95, y: 300 }, 390, 844), { x: 95, y: 280 });
  assert.deepEqual(copyFeedbackPosition({ x: 0, y: 4 }, 390, 844), { x: 16, y: 24 });
  assert.deepEqual(copyFeedbackPosition({ x: 391, y: 900 }, 390, 844), { x: 374, y: 828 });
});

test('Option resolves an alternate action without mutating its identity or disabled state', () => {
  const calls = [];
  const base = { kind: 'action', id: 'image', label: 'Copy Image', icon: 'copy',
    danger: true, shortcut: 'C', disabled: true, onSelect: () => calls.push('image') };
  const entry = { ...base, alt: { label: 'Copy Image Link', onSelect: () => calls.push('link') } };
  assert.equal(resolveAction(base, true), base);
  assert.equal(resolveAction(entry, false), entry);
  const other = resolveAction(entry, true);
  assert.equal(other.id, base.id);
  assert.equal(other.label, 'Copy Image Link');
  assert.equal(other.icon, base.icon);
  assert.equal(other.disabled, true);
  assert.equal(other.danger, undefined);
  assert.equal(other.shortcut, undefined);
  other.onSelect();
  resolveAction(entry, false).onSelect();
  assert.deepEqual(calls, ['link', 'image']);
});

test('anchor restoration compensates for a reflow above the first visible row', t => {
  const css = Object.getOwnPropertyDescriptor(globalThis, 'CSS');
  Object.defineProperty(globalThis, 'CSS', { configurable: true, value: { escape: id => id } });
  t.after(() => css ? Object.defineProperty(globalThis, 'CSS', css) : delete globalThis.CSS);
  let top = 75;
  const row = { dataset: { itemId: 'first' }, getBoundingClientRect: () => ({ top, bottom: top + 80, height: 80 }) };
  const viewport = {
    scrollTop: 260, clientHeight: 400, getBoundingClientRect: () => ({ top: 100, bottom: 500 }),
    querySelectorAll: () => [{ getBoundingClientRect: () => ({ bottom: 100 }) }, row],
    querySelector: selector => selector === '[data-item-id="first"]' ? row : null
  };
  const anchor = captureFeedAnchor(viewport);
  assert.equal(anchor.offset, -25);
  top += 63;
  assert.equal(restoreFeedAnchor(viewport, anchor), row);
  assert.equal(viewport.scrollTop, 323);
});

test('vertical grid navigation follows the closest column on uneven final rows', () => {
  const rows = [[0, 0], [40, 0], [80, 0], [0, 45], [40, 45], [0, 90]].map(([left, top]) =>
    ({ getBoundingClientRect: () => ({ left, top }) }));
  assert.equal(gridNeighbor(rows, 2, 1), 4);
  assert.equal(gridNeighbor(rows, 4, -1), 1);
  assert.equal(gridNeighbor(rows, 4, 1), 5);
  assert.equal(gridNeighbor(rows, 5, 1), undefined);
});

test('five captures can overlap and out-of-order failures return ahead of newer typing', async t => {
  storage(t);
  const draft = createDrafts()('library', 'channel:1');
  const value = body => ({ body, files: [], split: false });
  const completions = [];
  const pending = [];
  for (let i = 0; i < 5; i++) {
    draft.set(value('save ' + i));
    pending.push(draft.submit(posts => {
      assert.equal(posts[0].body, 'save ' + i);
      return new Promise(resolve => completions.push(resolve));
    }, true));
    assert.equal(draft.value.body, '');
  }
  draft.set(value('next draft'));
  for (const i of [4, 2, 0, 3, 1]) completions[i](i % 2 ? 0 : 1);
  assert.deepEqual(await Promise.all(pending), [true, false, true, false, true]);
  assert.equal(draft.value.body, 'save 1\nsave 3\nnext draft');
  assert.equal(createDrafts()('library', 'channel:1').value.body, draft.value.body);
});

test('the drag preview covers the same distance in the same time at different refresh rates', () => {
  const start = { x: 0, y: 8, rotation: 0 };
  const target = { x: 600, y: -120 };
  const tick = (pose, hz) => advanceDragPreview(pose, target, 1000 / hz);
  assert.deepEqual(advanceDragPreview(start, target, 0), start);
  assert.ok(Math.abs(tick(start, 60).x - 168) < 1e-6);
  assert.ok(Math.abs(tick(start, 60).rotation - 1.04) < 1e-6);
  for (const hz of [60, 90, 120, 240]) {
    let pose = start;
    for (let i = 0; i < hz / 10; i++) pose = tick(pose, hz);
    const reference = advanceDragPreview(start, target, 100);
    for (const key of ['x', 'y', 'rotation']) assert.ok(Math.abs(pose[key] - reference[key]) < 1e-6);
  }
  assert.equal(advanceDragPreview(start, { x: -800, y: 0 }, 3000).rotation, -4);
});

test('only short, non-leading final extensions can be reserved in a clipped label', () => {
  for (const name of ['LICENSE', '.env', 'name.', 'name.123456789', 'draft.a-b', 'x.wav ']) {
    assert.equal(filenameSuffix(name), '');
  }
  assert.equal(filenameSuffix('archive.tar.gz'), '.gz');
  assert.equal(filenameSuffix('.env.local'), '.local');
  assert.equal(filenameSuffix('مسودة.MP4'), '.MP4');
  assert.equal(filenameSuffix('photo.12345678'), '.12345678');
});
